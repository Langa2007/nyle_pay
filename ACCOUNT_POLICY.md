# NylePay Account & Privacy Policy

This document outlines how NylePay manages user account identifiers, security, and data lifecycle in compliance with Kenyan laws (Data Protection Act, 2019).

## 1. Account Creation & Identifiers

### The NylePay Account Number
Each user is assigned a unique **NylePay Account Number** upon successful registration and KYC verification.

- **Format**: Alphanumeric (exactly 11 characters)
- **Structure**: `NPY` followed by exactly 8 random alphanumeric characters (e.g., `NPYAZJ78923`).
- **Generation**: The 8-character suffix is generated using a cryptographically secure random generator to ensure unpredictability.
- **Purpose**: This number acts as the primary identifier for P2P transfers within the NylePay ecosystem, similar to a bank account number.

### Privacy of Identifiers
- **Masking**: In the UI and public receipts, the account number is partially masked (e.g., `NPYAZJ*****`).
- **Internal Only**: The full account number is never shared with third parties (merchants, aggregators) unless explicitly authorized by the user for a specific settlement.
- **Phone Number Privacy**: A user's M-Pesa or mobile number is not exposed in recipient search results. Internal KSH transfers may use a verified email address or phone number for transfers up to KES 10,000; higher-risk transfers require the full NylePay account number. Recipient previews remain limited and mask the account number.

## 2. No-Recycling Policy (Kenyan Law Compliance)

In accordance with the **Kenyan Data Protection Act (2019)** and CBK guidelines, NylePay enforces a strict **Zero-Recycling Policy**.

> **The Rule**: Once a NylePay Account Number is issued to a person, it is permanently linked to that individual's identity (ID/Passport) in our archives.

- **Inactive Accounts**: If a user stops using NylePay, the account is marked as `INACTIVE`.
- **Closure**: If a user requests account deletion, the number is `RETIRED`. It will **NEVER** be reassigned to a new user, even decades later.
- **Rationale**: Recycling account numbers poses a massive security risk (impersonation, misdirected funds) and violates the user's right to privacy regarding their historical financial footprint.

## 3. Account Inheritance & Succession (Case of Death)

NylePay provides a secure framework for the transfer of funds in the event of a user's demise, following Kenyan succession laws.

### Next of Kin (NoK)
Users can record a **Next of Kin** through the account API. The details are encrypted at rest and retrievable only by that account owner through the current API. Compliance retrieval and independent nominee verification are not implemented. Recording a nominee does not itself grant access to the account.

### The Claim Process
1. **Claim**: A claimant with a signed-in, email-verified account submits the deceased user's NylePay account number, relationship, evidence references, and a payout destination.
2. **Verification**: A compliance officer reviews the death certificate and succession documents and records separate verification decisions. The references submitted in the app are not themselves proof; authoritative verification must be completed by staff.
3. **Succession Documents**: In line with the *Law of Succession Act (Cap 160)*, the claimant must provide:
   - Letters of Administration (if intestate) OR
   - Grant of Probate (if there was a will).
4. **Account Hold**: Approval places the deceased user's account on hold. Existing legal holds prevent approval or settlement.
5. **Manual Payout**: NylePay does not initiate a payout automatically. An authorized operator must complete the payout to the claimant's previously verified bank account or the claimant's own NylePay wallet through the approved operational process, then record the payout reference. The account cannot be closed while any wallet balance remains.
6. **Account Retirement**: After the balance is cleared and the manual payout reference is recorded, the original account number is permanently retired and never recycled.

**Operational limitation:** The Go service currently supports claim intake, compliance review, account holds, verified-destination checks, payout-reference recording, and retirement. It does not upload documents, verify them with authorities, or initiate/record the actual wallet-to-wallet or bank ledger movement. Those manual payout controls must be completed and evidenced outside the service before settlement; the service rejects settlement while balances remain.

## 4. Security Measures
- **Encryption**: Covered profile, bank, crypto-address, merchant, checkout-contact, next-of-kin, and succession fields are encrypted at rest using application-level AES-GCM. Email, phone, and other supported lookups use keyed hashes. Transaction metadata and some provider payloads may still contain unencrypted PII, so the broader promise that *all* PII is encrypted is not yet fully enforced. The encryption key must remain stable and backed up; key rotation is not currently implemented.
- **Access Control**: Succession claim details and actions require the dedicated `COMPLIANCE` role. Authorized compliance requests are written to the append-only audit log before the request is served; the request fails closed if audit logging is unavailable. The database trigger prevents ordinary application updates/deletes, but database owners and superusers remain outside that protection. Compliance-role assignment must be performed through a trusted operator process.
- **Data Residency**: This application does not enforce a particular hosting region. The deployment owner must select and verify an appropriate region and provider configuration before making a residency commitment.
