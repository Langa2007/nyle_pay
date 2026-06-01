# NylePay Admin Console

React/Vite operations console for NylePay administrators.

## Scope

- Admin authentication through `/api/auth/login`
- Dashboard metrics from `/api/admin/metrics`
- Transaction monitoring and status updates
- Reversal review recording
- User/KYC status oversight
- Legal hold controls for government or court requests
- GDPR/data rights and government issue work queues
- Risk, rail health, and failed webhook retry views

The app uses live backend data when an authenticated admin token is available. If an endpoint is unavailable during local development, the interface keeps rendering with built-in fallback data so the workflow can still be reviewed.

## Local Development

```powershell
npm install
npm run dev
```

Set `VITE_API_BASE_URL` when the Spring API is running somewhere other than the current origin.

Local development defaults to the Render backend through `.env.development`:

```env
VITE_API_BASE_URL=https://nyle-pay.onrender.com
```
