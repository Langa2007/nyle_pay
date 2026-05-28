# NylePay Auth And Session Security

This document explains how NylePay stores login sessions, app PINs, and merchant dashboard tokens. It does not contain provider API keys or environment secrets.

## Mobile App PIN And JWT Storage

The NylePay mobile app uses a 4 digit app PIN for local unlock and transaction confirmation. The PIN is not a JWT. JWTs are still used as backend API bearer tokens after email-code authentication.

Current model:

- `/api/auth/business-access/confirm` returns a signed JWT session token.
- The app stores the user profile JSON, including the JWT token, in OS-backed secure storage through `flutter_secure_storage`.
- The app does not persist the raw 4 digit PIN. It stores a salted, iterated local PIN verifier in secure storage under `nylepay.pinVerifier`.
- `SharedPreferences` only keeps non-secret session metadata such as `nylepay.lastSeen`.
- If the app is not opened for 14 days, the local secure session is cleared and the user must authenticate again.
- Existing installs that previously had `nylepay.profile`, `nylepay.pin`, or `nylepay.biometrics` in `SharedPreferences` are migrated to secure storage and the old plain values are removed.

Platform protection:

- Android: Android Keystore / encrypted app storage through the secure-storage plugin.
- iOS/macOS: Keychain.
- Windows: platform-protected credential storage.
- Web builds are weaker than native mobile because browser storage is only as safe as the browser profile and origin security.

Backend PIN model:

- `/api/app-pin/setup` receives the PIN over HTTPS with a valid bearer JWT.
- The backend stores only `PasswordEncoder` output in `User.appPinHash`.
- `/api/app-pin/verify` compares the submitted PIN against the hash and updates `appLastUnlockAt`.

## Merchant Web Login

Merchant web login uses password plus email-code verification:

- The user enters email and password.
- `POST /api/auth/business-access/request` validates the password and sends a 6 digit code.
- `POST /api/auth/business-access/confirm` verifies the code and returns a JWT.
- Merchant dashboard API calls send the JWT as `Authorization: Bearer <token>`.
- On startup, merchant-web validates the current token with `GET /api/business/me`.

Current browser storage model:

- The JWT is stored in `sessionStorage`, not `localStorage`.
- The session is browser-tab scoped and does not survive a full browser restart.
- The session has a 30 minute idle timeout enforced client-side.
- Old `localStorage` sessions are migrated once into the session flow and then removed.
- Logout clears both session and legacy local storage keys.

Why this is stronger than the old version:

- The previous merchant-web stored `npy_business_session` in `localStorage`, which persists across browser restarts.
- `localStorage` tokens are exposed to any successful XSS and stay available until manually cleared or token expiry.
- `sessionStorage` reduces persistence and accidental reuse, although it is still JavaScript-readable.

Production hardening still recommended:

- Move web sessions to backend-set `HttpOnly`, `Secure`, `SameSite=Lax` or `SameSite=Strict` cookies.
- Add CSRF protection if cookie-based auth is introduced.
- Add a strict Content Security Policy to reduce XSS risk.
- Keep JWT access tokens short-lived and rotate refresh tokens server-side.
- Rate-limit password attempts and email-code verification.
- Re-authenticate for high-risk merchant actions such as production key reveal, settlement-account changes, or going live.

## JWT Secret Handling

JWTs are signed by the backend using `JWT_SECRET`.

Production rules:

- Use a long random secret, not a human password.
- Keep it only in environment/secret-manager storage.
- Rotate it after suspected exposure.
- Treat JWTs as bearer credentials: anyone holding a valid token can call protected APIs until expiry or revocation.

## Important Limits

A 4 digit PIN has only 10,000 combinations. The local verifier is stronger than storing the raw PIN, but the PIN must still be backed by device lock, secure storage, server-side checks, rate limits, and transaction controls.
