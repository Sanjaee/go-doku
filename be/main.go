package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// ============================================================
// CONFIG
// ============================================================

type Config struct {
	DokuClientID  string
	DokuSecretKey string
	DokuBaseURL   string // sandbox: https://api-sandbox.doku.com | prod: https://api.doku.com
	CallbackURL   string
	NotifyURL     string
	FEURL         string
	DSN           string
	Port          string
}

func loadConfig() Config {
	return Config{
		DokuClientID:  getEnv("DOKU_CLIENT_ID", getEnv("DOKU_MALL_ID", "MCH-0001-XXXXXXXXXXXXXXXX")),
		DokuSecretKey: getEnv("DOKU_SECRET_KEY", getEnv("DOKU_SHARED_KEY", "your-secret-key")),
		DokuBaseURL:   getEnv("DOKU_BASE_URL", "https://api-sandbox.doku.com"),
		CallbackURL:   getEnv("CALLBACK_URL", "http://localhost:8080/payment/callback"),
		NotifyURL:     getEnv("NOTIFY_URL", "http://localhost:8080/payment/notify"),
		FEURL:         getEnv("FE_URL", "http://localhost:3000"),
		DSN:           getEnv("DATABASE_DSN", ""),
		Port:          getEnv("PORT", "8080"),
	}
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

// ============================================================
// DATABASE MODELS
// ============================================================

type Product struct {
	ID          uint   `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string `gorm:"size:255;not null" json:"name"`
	Description string `gorm:"type:text" json:"description"`
	Price       int64  `gorm:"not null" json:"price"`
	ImageURL    string `gorm:"size:512" json:"image_url"`
	Stock       int    `gorm:"default:99" json:"stock"`
}

type Payment struct {
	ID            uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	InvoiceNumber string    `gorm:"uniqueIndex;size:64;not null" json:"invoice_number"`
	Amount        int64     `gorm:"not null" json:"amount"`
	Description   string    `gorm:"type:text" json:"description"`
	ProductIDs    string    `gorm:"size:256" json:"product_ids"` // comma-separated, e.g. "1,5,6"
	Currency      string    `gorm:"size:3;default:'IDR'" json:"currency"`
	CustomerName  string    `gorm:"size:255" json:"customer_name"`
	CustomerEmail string    `gorm:"size:128" json:"customer_email"`
	CustomerPhone string    `gorm:"size:16" json:"customer_phone"`
	Status        string    `gorm:"size:32;default:'PENDING'" json:"status"`
	SessionID     string    `gorm:"size:128" json:"session_id"`
	TokenID       string    `gorm:"size:256" json:"token_id"`
	PaymentURL    string    `gorm:"size:512" json:"payment_url"`
	ExpiredDate   string    `gorm:"size:20" json:"expired_date"`
	PaymentMethod string    `gorm:"size:64" json:"payment_method"`
	RequestID     string    `gorm:"size:128" json:"request_id"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ============================================================
// DOKU REQUEST / RESPONSE STRUCTS
// ============================================================

type CreatePaymentRequest struct {
	InvoiceNumber       string   `json:"invoice_number" binding:"required"`
	Amount              int64    `json:"amount" binding:"required,min=1"`
	CustomerName        string   `json:"customer_name"`
	CustomerEmail       string   `json:"customer_email"`
	CustomerPhone       string   `json:"customer_phone"`
	Description         string   `json:"description"`
	PaymentMethodTypes  []string `json:"payment_method_types"`
}

type CartItem struct {
	ProductID uint `json:"product_id" binding:"required"`
	Quantity  int  `json:"quantity" binding:"required,min=1"`
}

type CheckoutCartRequest struct {
	Items   []CartItem `json:"items" binding:"required,min=1"`
	Name    string     `json:"name" binding:"required"`
	Email   string     `json:"email" binding:"required,email"`
}

type DokuCheckoutRequest struct {
	Order    DokuOrder    `json:"order"`
	Payment  DokuPayment  `json:"payment"`
	Customer DokuCustomer `json:"customer,omitempty"`
}

type DokuOrder struct {
	Amount             int64  `json:"amount"`
	InvoiceNumber      string `json:"invoice_number"`
	Currency           string `json:"currency,omitempty"`
	CallbackURL        string `json:"callback_url,omitempty"`
	CallbackURLResult  string `json:"callback_url_result,omitempty"`
	Language           string `json:"language,omitempty"`
	AutoRedirect       bool   `json:"auto_redirect,omitempty"`
}

type DokuPayment struct {
	PaymentDueDate     int      `json:"payment_due_date,omitempty"`
	PaymentMethodTypes []string `json:"payment_method_types,omitempty"`
}

type DokuCustomer struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	Phone string `json:"phone,omitempty"`
}

type DokuCheckoutResponse struct {
	Message  []string      `json:"message"`
	Response DokuResponse  `json:"response"`
}

type DokuResponse struct {
	Order   DokuResponseOrder   `json:"order"`
	Payment DokuResponsePayment `json:"payment"`
	UUID    interface{}         `json:"uuid"`
	Headers DokuResponseHeaders `json:"headers"`
}

type DokuResponseOrder struct {
	Amount        string `json:"amount"`
	InvoiceNumber string `json:"invoice_number"`
	Currency      string `json:"currency"`
	SessionID     string `json:"session_id"`
	CallbackURL   string `json:"callback_url"`
}

type DokuResponsePayment struct {
	PaymentMethodTypes []string `json:"payment_method_types"`
	PaymentDueDate     int      `json:"payment_due_date"`
	TokenID            string   `json:"token_id"`
	URL                string   `json:"url"`
	ExpiredDate        string   `json:"expired_date"`
}

type DokuResponseHeaders struct {
	RequestID string `json:"request_id"`
	Signature string `json:"signature"`
	Date      string `json:"date"`
	ClientID  string `json:"client_id"`
}

type DokuNotification struct {
	Order struct {
		InvoiceNumber string `json:"invoice_number"`
		Amount        int64  `json:"amount"`
	} `json:"order"`
	Transaction struct {
		Status             string `json:"status"`
		Date               string `json:"date"`
		OriginalRequestID  string `json:"original_request_id"`
	} `json:"transaction"`
	Service struct {
		ID string `json:"id"`
	} `json:"service"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
}

// ============================================================
// DOKU SIGNATURE HELPER
// ============================================================

func generateDigest(body []byte) string {
	hash := sha256.Sum256(body)
	return base64.StdEncoding.EncodeToString(hash[:])
}

func generateSignature(clientID, requestID, timestamp, targetPath, digest, secretKey string) string {
	component := fmt.Sprintf(
		"Client-Id:%s\nRequest-Id:%s\nRequest-Timestamp:%s\nRequest-Target:%s\nDigest:%s",
		clientID, requestID, timestamp, targetPath, digest,
	)
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte(component))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return "HMACSHA256=" + sig
}

// ============================================================
// DOKU SERVICE
// ============================================================

type DokuService struct {
	cfg Config
}

func NewDokuService(cfg Config) *DokuService {
	return &DokuService{cfg: cfg}
}

func (s *DokuService) CreateCheckout(req CreatePaymentRequest) (*DokuCheckoutResponse, string, error) {
	targetPath := "/checkout/v1/payment"
	endpoint := s.cfg.DokuBaseURL + targetPath

	callbackURL := strings.TrimSuffix(s.cfg.CallbackURL, "/")
	if callbackURL == "" || strings.Contains(callbackURL, "result.html") {
		callbackURL = strings.TrimSuffix(s.cfg.FEURL, "/") + "/payment/callback"
		log.Printf("[DOKU] CALLBACK_URL invalid, using %s", callbackURL)
	}
	log.Printf("[DOKU] Creating checkout callback_url=%s callback_url_result=%s", callbackURL, callbackURL)

	dokuReq := DokuCheckoutRequest{
		Order: DokuOrder{
			Amount:            req.Amount,
			InvoiceNumber:     req.InvoiceNumber,
			Currency:          "IDR",
			CallbackURL:       callbackURL,
			CallbackURLResult: callbackURL,
			Language:          "ID",
			AutoRedirect:      true,
		},
		Payment: DokuPayment{
			PaymentDueDate:     60,
			PaymentMethodTypes: req.PaymentMethodTypes,
		},
		Customer: DokuCustomer{
			Name:  req.CustomerName,
			Email: req.CustomerEmail,
			Phone: req.CustomerPhone,
		},
	}

	bodyBytes, err := json.Marshal(dokuReq)
	if err != nil {
		return nil, "", fmt.Errorf("marshal request: %w", err)
	}

	requestID := uuid.New().String()
	timestamp := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	digest := generateDigest(bodyBytes)
	signature := generateSignature(s.cfg.DokuClientID, requestID, timestamp, targetPath, digest, s.cfg.DokuSecretKey)

	httpReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, "", fmt.Errorf("create http request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Client-Id", s.cfg.DokuClientID)
	httpReq.Header.Set("Request-Id", requestID)
	httpReq.Header.Set("Request-Timestamp", timestamp)
	httpReq.Header.Set("Signature", signature)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, "", fmt.Errorf("do http request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("DOKU API error %d: %s", resp.StatusCode, string(respBody))
	}

	var dokuResp DokuCheckoutResponse
	if err := json.Unmarshal(respBody, &dokuResp); err != nil {
		return nil, "", fmt.Errorf("unmarshal response: %w", err)
	}

	return &dokuResp, requestID, nil
}

func (s *DokuService) VerifyNotificationSignature(clientID, requestID, responseTimestamp, targetPath, digest, receivedSig string) bool {
	component := fmt.Sprintf(
		"Client-Id:%s\nRequest-Id:%s\nRequest-Timestamp:%s\nRequest-Target:%s\nDigest:%s",
		clientID, requestID, responseTimestamp, targetPath, digest,
	)
	mac := hmac.New(sha256.New, []byte(s.cfg.DokuSecretKey))
	mac.Write([]byte(component))
	expected := "HMACSHA256=" + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(receivedSig))
}

// ============================================================
// HANDLER
// ============================================================

type PaymentHandler struct {
	db   *gorm.DB
	doku *DokuService
	cfg  Config
}

func NewPaymentHandler(db *gorm.DB, doku *DokuService, cfg Config) *PaymentHandler {
	return &PaymentHandler{db: db, doku: doku, cfg: cfg}
}

// POST /api/payment/create
func (h *PaymentHandler) CreatePayment(c *gin.Context) {
	var req CreatePaymentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var existing Payment
	if result := h.db.Where("invoice_number = ?", req.InvoiceNumber).First(&existing); result.Error == nil {
		c.JSON(http.StatusOK, gin.H{
			"message":     "payment already created",
			"payment_id":  existing.ID,
			"payment_url": existing.PaymentURL,
			"status":      existing.Status,
		})
		return
	}

	dokuResp, requestID, err := h.doku.CreateCheckout(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("failed to create DOKU checkout: %v", err)})
		return
	}

	if len(dokuResp.Message) == 0 || dokuResp.Message[0] != "SUCCESS" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "DOKU responded with non-success", "message": dokuResp.Message})
		return
	}

	payment := Payment{
		InvoiceNumber: req.InvoiceNumber,
		Amount:        req.Amount,
		Currency:      "IDR",
		Description:   req.Description,
		CustomerName:  req.CustomerName,
		CustomerEmail: req.CustomerEmail,
		CustomerPhone: req.CustomerPhone,
		Status:        "PENDING",
		SessionID:     dokuResp.Response.Order.SessionID,
		TokenID:       dokuResp.Response.Payment.TokenID,
		PaymentURL:    dokuResp.Response.Payment.URL,
		ExpiredDate:   dokuResp.Response.Payment.ExpiredDate,
		RequestID:     requestID,
	}

	if err := h.db.Create(&payment).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("save payment: %v", err)})
		return
	}

	log.Printf("[PAYMENT] Created invoice=%s amount=%d status=%s", payment.InvoiceNumber, payment.Amount, payment.Status)
	c.JSON(http.StatusCreated, gin.H{
		"message":        "payment created",
		"payment_id":     payment.ID,
		"invoice_number": payment.InvoiceNumber,
		"amount":         payment.Amount,
		"payment_url":    payment.PaymentURL,
		"expired_date":   payment.ExpiredDate,
		"status":         payment.Status,
	})
}

// GET /api/payment/:invoice_number
func (h *PaymentHandler) GetPayment(c *gin.Context) {
	invoiceNumber := c.Param("invoice_number")

	var payment Payment
	if err := h.db.Where("invoice_number = ?", invoiceNumber).First(&payment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "payment not found"})
		return
	}

	c.JSON(http.StatusOK, payment)
}

// GET /api/payments
func (h *PaymentHandler) ListPayments(c *gin.Context) {
	var payments []Payment
	query := h.db.Order("created_at desc")
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if err := query.Find(&payments).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": payments, "total": len(payments)})
}

// POST /payment/notify — DOKU HTTP Notification (Webhook)
func (h *PaymentHandler) HandleNotification(c *gin.Context) {
	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot read body"})
		return
	}

	clientID := c.GetHeader("Client-Id")
	requestID := c.GetHeader("Request-Id")
	requestTimestamp := c.GetHeader("Request-Timestamp")
	receivedSig := c.GetHeader("Signature")
	targetPath := c.Request.URL.Path

	if clientID != "" && receivedSig != "" {
		digest := generateDigest(bodyBytes)
		if !h.doku.VerifyNotificationSignature(clientID, requestID, requestTimestamp, targetPath, digest, receivedSig) {
			log.Printf("[NOTIFY] Invalid signature - clientId: %s requestId: %s", clientID, requestID)
		}
	}

	var notif DokuNotification
	if err := json.Unmarshal(bodyBytes, &notif); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid notification body"})
		return
	}

	invoiceNumber := notif.Order.InvoiceNumber
	txStatus := notif.Transaction.Status
	channelID := notif.Channel.ID

	log.Printf("[NOTIFY] invoice=%s status=%s channel=%s", invoiceNumber, txStatus, channelID)

	internalStatus := "PENDING"
	switch txStatus {
	case "SUCCESS":
		internalStatus = "SUCCESS"
	case "FAILED", "CANCELED":
		internalStatus = "FAILED"
	case "EXPIRED":
		internalStatus = "EXPIRED"
	}

	if err := h.db.Model(&Payment{}).Where("invoice_number = ?", invoiceNumber).Updates(map[string]interface{}{
		"status":         internalStatus,
		"payment_method": channelID,
		"updated_at":     time.Now(),
	}).Error; err != nil {
		log.Printf("[NOTIFY] failed to update %s: %v", invoiceNumber, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update failed"})
		return
	}

	if internalStatus == "SUCCESS" {
		var p Payment
		if err := h.db.Where("invoice_number = ?", invoiceNumber).First(&p).Error; err == nil {
			log.Printf("[NOTIFY] SUCCESS invoice=%s amount=%d product_ids=%s items=%s", p.InvoiceNumber, p.Amount, p.ProductIDs, p.Description)
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": "OK"})
}

// GET /payment/callback — Browser redirect after payment (ke payment.html detail produk)
func (h *PaymentHandler) HandleCallback(c *gin.Context) {
	getParam := func(key string) string {
		if v := c.Query(key); v != "" {
			return v
		}
		if v := c.PostForm(key); v != "" {
			return v
		}
		return ""
	}
	invoiceNumber := getParam("invoice_number")
	if invoiceNumber == "" {
		invoiceNumber = getParam("order_id")
	}
	if invoiceNumber == "" {
		invoiceNumber = getParam("invoice")
	}
	if invoiceNumber == "" {
		invoiceNumber = getParam("orderId")
	}
	if invoiceNumber == "" {
		invoiceNumber = getParam("transaction_id")
	}
	base := strings.TrimSuffix(h.cfg.FEURL, "/")
	if invoiceNumber == "" {
		log.Printf("[CALLBACK] no invoice — query: %v form: %v", c.Request.URL.Query(), c.Request.PostForm)
		http.Redirect(c.Writer, c.Request, base+"/payment.html?error=no_invoice", http.StatusFound)
		return
	}

	var payment Payment
	if err := h.db.Where("invoice_number = ?", invoiceNumber).First(&payment).Error; err != nil {
		log.Printf("[CALLBACK] payment not found invoice=%s", invoiceNumber)
		http.Redirect(c.Writer, c.Request, base+"/payment.html?error=not_found", http.StatusFound)
		return
	}

	log.Printf("[CALLBACK] invoice=%s status=%s amount=%d product_ids=%s", payment.InvoiceNumber, payment.Status, payment.Amount, payment.ProductIDs)
	dest := fmt.Sprintf("%s/payment.html?invoice=%s&status=%s", base, payment.InvoiceNumber, payment.Status)
	if payment.ProductIDs != "" {
		dest = fmt.Sprintf("%s/payment.html?invoice=%s&status=%s&product_ids=%s", base, payment.InvoiceNumber, payment.Status, payment.ProductIDs)
	}
	http.Redirect(c.Writer, c.Request, dest, http.StatusFound)
}

// GET /api/products
func (h *PaymentHandler) ListProducts(c *gin.Context) {
	var products []Product
	if err := h.db.Order("id asc").Find(&products).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": products, "total": len(products)})
}

// productInPaymentIDs returns true if productID is in the comma-separated product_ids
func productInPaymentIDs(productID uint, productIDs string) bool {
	if productIDs == "" {
		return false
	}
	idStr := fmt.Sprintf("%d", productID)
	for _, id := range strings.Split(productIDs, ",") {
		if strings.TrimSpace(id) == idStr {
			return true
		}
	}
	return false
}

// GET /api/products/:id — Detail produk + status pembayaran sukses
func (h *PaymentHandler) GetProductDetail(c *gin.Context) {
	idParam := c.Param("id")
	var product Product
	if err := h.db.First(&product, idParam).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "produk tidak ditemukan"})
		return
	}

	var payments []Payment
	if err := h.db.Where("status = ?", "SUCCESS").Order("created_at desc").Find(&payments).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var lastPurchase *map[string]interface{}
	for _, p := range payments {
		if productInPaymentIDs(product.ID, p.ProductIDs) {
			lastPurchase = &map[string]interface{}{
				"invoice_number": p.InvoiceNumber,
				"status":         p.Status,
				"amount":         p.Amount,
				"created_at":     p.CreatedAt,
			}
			break
		}
	}

	resp := gin.H{"data": product}
	if lastPurchase != nil {
		resp["purchase_status"] = "SUCCESS"
		resp["last_purchase"] = *lastPurchase
	} else {
		resp["purchase_status"] = nil
		resp["last_purchase"] = nil
	}

	c.JSON(http.StatusOK, resp)
}

// POST /api/checkout/cart — checkout from cart items
func (h *PaymentHandler) CheckoutCart(c *gin.Context) {
	var req CheckoutCartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var total int64
	var descParts []string
	for _, item := range req.Items {
		var p Product
		if err := h.db.First(&p, item.ProductID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("product %d not found", item.ProductID)})
			return
		}
		subtotal := p.Price * int64(item.Quantity)
		total += subtotal
		descParts = append(descParts, fmt.Sprintf("%dx %s (Rp %s)", item.Quantity, p.Name, formatIDR(p.Price*int64(item.Quantity))))
	}
	if total < 10000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Minimum pembayaran Rp 10.000"})
		return
	}

	invoiceNumber := fmt.Sprintf("INV-%d", time.Now().UnixNano()%10000000000)
	description := strings.Join(descParts, ", ")
	var productIDStrs []string
	for _, item := range req.Items {
		productIDStrs = append(productIDStrs, fmt.Sprintf("%d", item.ProductID))
	}
	productIDs := strings.Join(productIDStrs, ",")

	createReq := CreatePaymentRequest{
		InvoiceNumber: invoiceNumber,
		Amount:        total,
		CustomerName:  req.Name,
		CustomerEmail: req.Email,
		Description:   description,
	}

	dokuResp, requestID, err := h.doku.CreateCheckout(createReq)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if len(dokuResp.Message) == 0 || dokuResp.Message[0] != "SUCCESS" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "DOKU error", "message": dokuResp.Message})
		return
	}

	payment := Payment{
		InvoiceNumber: invoiceNumber,
		Amount:        total,
		Description:   description,
		ProductIDs:    productIDs,
		CustomerName:  req.Name,
		CustomerEmail: req.Email,
		Status:        "PENDING",
		SessionID:     dokuResp.Response.Order.SessionID,
		TokenID:       dokuResp.Response.Payment.TokenID,
		PaymentURL:    dokuResp.Response.Payment.URL,
		ExpiredDate:   dokuResp.Response.Payment.ExpiredDate,
		RequestID:     requestID,
	}
	if err := h.db.Create(&payment).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	log.Printf("[PAYMENT] Cart checkout invoice=%s amount=%d product_ids=%s items=%s", payment.InvoiceNumber, payment.Amount, payment.ProductIDs, payment.Description)
	c.JSON(http.StatusOK, gin.H{
		"type":           "checkout",
		"payment_url":    payment.PaymentURL,
		"invoice_number": payment.InvoiceNumber,
	})
}

func formatIDR(n int64) string {
	s := fmt.Sprintf("%d", n)
	var res []byte
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			res = append(res, '.')
		}
		res = append(res, byte(c))
	}
	return string(res)
}

// POST /api/payment/checkout — form-urlencoded (for FE compatibility)
func (h *PaymentHandler) CheckoutForm(c *gin.Context) {
	amount := c.PostForm("amount")
	name := c.PostForm("name")
	email := c.PostForm("email")
	if amount == "" || name == "" || email == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing amount, name, or email"})
		return
	}

	var amt int64
	if _, err := fmt.Sscanf(amount, "%d", &amt); err != nil || amt < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid amount"})
		return
	}

	invoiceNumber := fmt.Sprintf("INV-%d", time.Now().UnixNano()%10000000000)
	req := CreatePaymentRequest{
		InvoiceNumber: invoiceNumber,
		Amount:        amt,
		CustomerName:  name,
		CustomerEmail: email,
	}

	dokuResp, requestID, err := h.doku.CreateCheckout(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	if len(dokuResp.Message) == 0 || dokuResp.Message[0] != "SUCCESS" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "DOKU error", "message": dokuResp.Message})
		return
	}

	payment := Payment{
		InvoiceNumber: invoiceNumber,
		Amount:        amt,
		CustomerName:  name,
		CustomerEmail: email,
		Status:        "PENDING",
		SessionID:     dokuResp.Response.Order.SessionID,
		TokenID:       dokuResp.Response.Payment.TokenID,
		PaymentURL:    dokuResp.Response.Payment.URL,
		ExpiredDate:   dokuResp.Response.Payment.ExpiredDate,
		RequestID:     requestID,
	}
	h.db.Create(&payment)
	log.Printf("[PAYMENT] Form checkout invoice=%s amount=%d", payment.InvoiceNumber, payment.Amount)

	c.JSON(http.StatusOK, gin.H{
		"type":        "checkout",
		"payment_url": payment.PaymentURL,
		"invoice_number": payment.InvoiceNumber,
	})
}

// ============================================================
// SEED
// ============================================================

func seedProducts(db *gorm.DB) {
	var count int64
	db.Model(&Product{}).Count(&count)
	if count > 0 {
		return
	}
	dummies := []Product{
		{Name: "Wireless Bluetooth Earbuds", Description: "Suara jernih, baterai tahan lama 24 jam. Cocok untuk olahraga dan perjalanan.", Price: 299000, ImageURL: "https://images.unsplash.com/photo-1598331668826-20cecc596b86?w=400&h=400&fit=crop", Stock: 50},
		{Name: "Smartwatch Pro Series", Description: "Monitor detak jantung, langkah harian, dan notifikasi ponsel. Layar AMOLED.", Price: 899000, ImageURL: "https://images.unsplash.com/photo-1523275335684-37898b6baf30?w=400&h=400&fit=crop", Stock: 30},
		{Name: "Mechanical Keyboard RGB", Description: "Switch Cherry MX, backlight RGB, cocok untuk gaming dan coding.", Price: 699000, ImageURL: "https://images.unsplash.com/photo-1541140532154-b024d705b90a?w=400&h=400&fit=crop", Stock: 25},
		{Name: "USB-C Hub 7-in-1", Description: "HDMI, USB 3.0, SD Card reader. Kompatibel dengan MacBook dan laptop USB-C.", Price: 249000, ImageURL: "https://images.unsplash.com/photo-1625723044792-44de16ccb4e9?w=400&h=400&fit=crop", Stock: 100},
		{Name: "Power Bank 20000mAh", Description: "Kapasitas besar, dual output USB. Charging cepat PD 18W.", Price: 189000, ImageURL: "https://images.unsplash.com/photo-1609091839311-d5365f9ff1c5?w=400&h=400&fit=crop", Stock: 80},
		{Name: "Mouse Wireless Ergonomic", Description: "Desain ergonomis, sensor 16000 DPI. Baterai hingga 70 hari.", Price: 199000, ImageURL: "https://images.unsplash.com/photo-1527864550417-7fd91fc51a46?w=400&h=400&fit=crop", Stock: 60},
	}
	for _, p := range dummies {
		db.Create(&p)
	}
	log.Printf("Seeded %d dummy products", len(dummies))
}

// ============================================================
// MAIN
// ============================================================

func main() {
	cfg := loadConfig()

	var db *gorm.DB
	var err error
	if cfg.DSN != "" {
		db, err = gorm.Open(postgres.Open(cfg.DSN), &gorm.Config{})
	} else {
		db, err = gorm.Open(sqlite.Open("payment.db"), &gorm.Config{})
	}
	if err != nil {
		log.Fatalf("failed to connect database: %v", err)
	}

	if err := db.AutoMigrate(&Product{}, &Payment{}); err != nil {
		log.Fatalf("auto migrate failed: %v", err)
	}
	seedProducts(db)

	dokuSvc := NewDokuService(cfg)
	handler := NewPaymentHandler(db, dokuSvc, cfg)

	r := gin.Default()
	r.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type")
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	})

	r.GET("/api/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "time": time.Now().UTC()})
	})

	r.GET("/api/products", handler.ListProducts)
	r.GET("/api/products/:id", handler.GetProductDetail)
	r.POST("/api/checkout/cart", handler.CheckoutCart)
	r.POST("/api/payment/create", handler.CreatePayment)
	r.POST("/api/payment/checkout", handler.CheckoutForm)
	r.GET("/api/payment/:invoice_number", handler.GetPayment)
	r.GET("/api/payments", handler.ListPayments)
	r.GET("/payment/callback", handler.HandleCallback)
	r.POST("/payment/notify", handler.HandleNotification)

	log.Printf("Server running on port %s", cfg.Port)
	if err := r.Run(":" + cfg.Port); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
