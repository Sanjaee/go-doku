# DOKU Payment Gateway

Integrasi [DOKU Checkout API](https://developers.doku.com/accept-payments/doku-checkout/integration-guide/backend-integration) dengan Golang (backend) dan HTML (frontend). Menggunakan **Client-Id + Secret Key** dengan signature HMAC-SHA256.

## Struktur

```
go-doku/
├── be/
│   ├── main.go      # Backend (Gin + GORM + DOKU Service)
│   ├── go.mod
│   └── Dockerfile
├── fe/
│   ├── index.html
│   ├── result.html
│   ├── nginx.conf
│   └── Dockerfile
├── docker-compose.yml
├── .env
└── README.md
```

## Menjalankan dengan Docker

```bash
# Copy .env dan isi DOKU_CLIENT_ID, DOKU_SECRET_KEY
cp .env.example .env

# Build dan jalankan
docker compose up -d

# Frontend: http://localhost:3000
# Backend API: http://localhost:8080
```

## Konfigurasi DOKU

Daftar di [DOKU Back Office](https://dashboard.doku.com/) untuk mendapatkan:
- **Client-Id** (format: `MCH-0001-XXXXXXXX`)
- **Secret Key**

Atur Notification URL di dashboard DOKU:
- **Notification URL**: `http://YOUR_DOMAIN:8080/payment/notify`

Callback URL diatur saat create checkout (env `CALLBACK_URL`).

## Environment Variables

| Variable | Default | Keterangan |
|----------|---------|------------|
| DOKU_CLIENT_ID | MCH-0001-XXXXXXXXXXXXXXXX | Client ID dari DOKU |
| DOKU_SECRET_KEY | - | Secret Key dari DOKU |
| DOKU_BASE_URL | https://api-sandbox.doku.com | Sandbox: `https://api-sandbox.doku.com`, Prod: `https://api.doku.com` |
| CALLBACK_URL | http://localhost:8080/payment/callback | URL redirect setelah pembayaran |
| NOTIFY_URL | http://localhost:8080/payment/notify | Webhook notification |
| FE_URL | http://localhost:3000 | URL frontend |
| DATABASE_DSN | (postgres) | Kosongkan untuk SQLite |
| PORT | 8080 | Port server |

## API Endpoints

| Method | Path | Keterangan |
|--------|------|------------|
| POST | /api/payment/create | Create payment (JSON body) |
| POST | /api/payment/checkout | Create checkout (form-urlencoded), return payment_url |
| GET | /api/payment/:invoice_number | Get payment by invoice |
| GET | /api/payments | List payments (?status=PENDING) |
| GET | /payment/callback | Redirect dari DOKU (Back to Merchant) |
| POST | /payment/notify | Webhook notification dari DOKU |

## Contoh Request

**POST /api/payment/create** (JSON):
```json
{
  "invoice_number": "INV-20240221-001",
  "amount": 50000,
  "customer_name": "John Doe",
  "customer_email": "john@example.com",
  "customer_phone": "6281212345678",
  "payment_method_types": ["VIRTUAL_ACCOUNT_BCA", "CREDIT_CARD", "QRIS"]
}
```

**POST /api/payment/checkout** (form-urlencoded):
- amount, name, email

## Referensi

- [DOKU Checkout - Backend Integration](https://developers.doku.com/accept-payments/doku-checkout/integration-guide/backend-integration)
- [DOKU API - Signature Component](https://developers.doku.com/get-started-with-doku-api/signature-component)
