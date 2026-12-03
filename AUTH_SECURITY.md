# NylePay Authentication And Session Security

## Backend sessions

- Successful password login, business email confirmation, and email-OTP login create a persisted server-side session.
- Access JWTs expire after 15 minutes by default (`JWT_EXPIRATION`, milliseconds). They carry a session ID and are rejected if that session is missing, expired, or revoked.
- Refresh credentials are opaque random tokens. Only their SHA-256 digests are stored. Refreshing atomically consumes the previous token and issues a new token with a seven-day expiry (`JWT_REFRESH_EXPIRATION`, milliseconds).
- Reuse of a consumed refresh token revokes its session. Logout revokes the session immediately. Password reset revokes every session belonging to the account.
- The new session requirement intentionally invalidates previously issued stateless JWTs; users must sign in again after deployment.
- The API process expects TLS to be provided by its ingress or reverse proxy. Never send bearer or refresh tokens over unencrypted connections.

Refresh requests send `refreshToken` in a JSON body to `POST /api/auth/refresh-token`. Logout accepts the refresh token in a JSON body or an access bearer token. Password-reset email and reset requests use JSON bodies; OTP verification sends the OTP in a JSON body so it is not exposed in URL logs.

## App PIN

- `/api/app-pin/setup` accepts a four-digit PIN only with an authenticated session and stores a bcrypt hash, never the raw PIN.
- `/api/app-pin/verify` checks the stored hash. Five consecutive failures lock PIN verification for 30 minutes. Successful verification resets the failure counter and records the last unlock time.
- PIN failure state and lockout are persisted per user in PostgreSQL.
- The mobile app separately stores its local PIN verifier and profile/session data in OS-backed secure storage through `flutter_secure_storage`; it does not persist the raw PIN.

## Step-up verification

An authenticated user must request and verify a fresh emailed OTP before:

- registering or changing production merchant credentials (`PRODUCTION_CREDENTIALS`);
- changing a merchant settlement account (`SETTLEMENT_ACCOUNT`).

Challenges expire after five minutes, are limited to five verification attempts, and issuance is rate-limited to one per purpose per minute. Merchant-web exposes OTP request/verification helpers for these actions. Consumers of the API must complete the same OTP flow before calling either protected operation.

## Login and recovery

- Password login is locked after five failed attempts for 30 minutes. Failure-counter persistence errors fail the login request rather than being ignored.
- Password reset tokens and OTP values are sent in request bodies, not query strings. Password reset tokens are single-use and expire after twenty minutes.
- Login with account OTP enabled requires successful emailed OTP verification before a session is issued.

## Client storage and lifecycle

- Merchant-web keeps session data in `sessionStorage`, refreshes access credentials while the tab remains active, and enforces a 30-minute idle timeout. Refresh credentials are JavaScript-readable; an `HttpOnly`, `Secure`, `SameSite` cookie design plus CSRF protection and a strict CSP remain recommended.
- The mobile app persists its access and refresh credentials with the profile in platform-protected secure storage. Authenticated API requests refresh an access token shortly before expiry and persist the rotated pair.
- Legacy mobile sessions without a refresh credential are cleared and require sign-in after the strict session cutover.
- The mobile app also clears local session data after 14 days without use.

## JWT secret handling and limits

JWTs are signed using `JWT_SECRET`. Use a long random secret stored only in environment or secret-manager storage, and rotate it after suspected exposure. A bearer token remains a credential until it expires or its server-side session is revoked.

A four-digit PIN has only 10,000 combinations. Server-side throttling reduces online guessing but does not replace device security, account authentication, transaction-specific authorization, or fraud controls. Production deployment must terminate TLS and protect environment secrets.
