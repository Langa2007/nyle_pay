package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidNextOfKin             = errors.New("complete next-of-kin details are required")
	ErrInvalidSuccessionClaim       = errors.New("complete succession claim details are required")
	ErrInvalidSuccessionReview      = errors.New("claim ID, decision, and notes are required")
	ErrInvalidSuccessionSettlement  = errors.New("claim ID and manual payout reference are required")
	ErrInvalidSuccessionStatus      = errors.New("invalid succession claim status")
	ErrSuccessionClaimantIneligible = errors.New("claimant must have an active account with a verified email")
	ErrSuccessionAccountIneligible  = errors.New("target account is not eligible for succession")
	ErrSuccessionClaimExists        = errors.New("an active succession claim already exists")
	ErrSuccessionClaimState         = errors.New("succession claim is not in the required state")
	ErrSuccessionEvidenceUnverified = errors.New("succession evidence must be verified")
	ErrSuccessionLegalHold          = errors.New("legal hold prevents succession settlement")
	ErrSuccessionBalanceNotCleared  = errors.New("wallet balances must be cleared before succession settlement")
	ErrUnverifiedBeneficiary        = errors.New("payout destination must be a verified beneficiary account")
)

type NextOfKin struct {
	Name         string `json:"name"`
	Phone        string `json:"phone"`
	Relationship string `json:"relationship"`
}

type SuccessionClaimInput struct {
	ClaimantUserID              int64
	TargetAccountNumber         string
	Relationship                string
	DeathCertificateReference   string
	SuccessionDocumentReference string
	PayoutMethod                string
	PayoutDestination           string
	BankCode                    string
}

type SuccessionClaim struct {
	ID                          int64      `json:"id"`
	DeceasedUserID              int64      `json:"deceasedUserId"`
	ClaimantUserID              int64      `json:"claimantUserId"`
	TargetAccountNumber         string     `json:"targetAccountNumber"`
	Relationship                string     `json:"relationship"`
	DeathCertificateReference   string     `json:"deathCertificateReference"`
	SuccessionDocumentReference string     `json:"successionDocumentReference"`
	PayoutMethod                string     `json:"payoutMethod"`
	PayoutDestination           string     `json:"payoutDestination"`
	PayoutAccountName           string     `json:"payoutAccountName"`
	Status                      string     `json:"status"`
	ReviewNotes                 string     `json:"reviewNotes"`
	ReviewerUserID              *int64     `json:"reviewerUserId,omitempty"`
	ReviewedAt                  *time.Time `json:"reviewedAt,omitempty"`
	PayoutReference             string     `json:"payoutReference"`
	SettledBy                   *int64     `json:"settledBy,omitempty"`
	SettledAt                   *time.Time `json:"settledAt,omitempty"`
	CreatedAt                   time.Time  `json:"createdAt"`
}

func (p *Postgres) SetNextOfKin(ctx context.Context, userID int64, input NextOfKin) error {
	input.Name = strings.TrimSpace(input.Name)
	input.Phone = strings.TrimSpace(input.Phone)
	input.Relationship = strings.TrimSpace(input.Relationship)
	if userID <= 0 || input.Name == "" || input.Phone == "" || input.Relationship == "" {
		return ErrInvalidNextOfKin
	}
	encryptedName, err := p.encryptPII(input.Name)
	if err != nil {
		return err
	}
	encryptedPhone, err := p.encryptPII(input.Phone)
	if err != nil {
		return err
	}
	encryptedRelationship, err := p.encryptPII(input.Relationship)
	if err != nil {
		return err
	}
	_, err = p.db.ExecContext(ctx, `
INSERT INTO user_next_of_kin (user_id, name, phone, relationship, updated_at)
VALUES ($1, $2, $3, $4, CURRENT_TIMESTAMP)
ON CONFLICT (user_id) DO UPDATE
SET name = EXCLUDED.name, phone = EXCLUDED.phone,
    relationship = EXCLUDED.relationship, updated_at = CURRENT_TIMESTAMP`,
		userID, encryptedName, encryptedPhone, encryptedRelationship)
	if err != nil {
		return fmt.Errorf("save next-of-kin details: %w", err)
	}
	return nil
}

func (p *Postgres) NextOfKin(ctx context.Context, userID int64) (NextOfKin, error) {
	var relative NextOfKin
	err := p.db.QueryRowContext(ctx, `
SELECT name, phone, relationship
FROM user_next_of_kin WHERE user_id = $1`, userID).Scan(
		&relative.Name, &relative.Phone, &relative.Relationship,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return NextOfKin{}, ErrNotFound
	}
	if err != nil {
		return NextOfKin{}, err
	}
	relative.Name, err = p.decryptPII(relative.Name)
	if err != nil {
		return NextOfKin{}, err
	}
	relative.Phone, err = p.decryptPII(relative.Phone)
	if err != nil {
		return NextOfKin{}, err
	}
	relative.Relationship, err = p.decryptPII(relative.Relationship)
	return relative, err
}

func (p *Postgres) CreateSuccessionClaim(ctx context.Context, input SuccessionClaimInput) error {
	input.TargetAccountNumber = strings.ToUpper(strings.TrimSpace(input.TargetAccountNumber))
	input.Relationship = strings.TrimSpace(input.Relationship)
	input.DeathCertificateReference = strings.TrimSpace(input.DeathCertificateReference)
	input.SuccessionDocumentReference = strings.TrimSpace(input.SuccessionDocumentReference)
	input.PayoutMethod = strings.ToUpper(strings.TrimSpace(input.PayoutMethod))
	input.PayoutDestination = strings.TrimSpace(input.PayoutDestination)
	input.BankCode = strings.TrimSpace(input.BankCode)
	if input.ClaimantUserID <= 0 || !IsNylePayAccountNumber(input.TargetAccountNumber) ||
		input.Relationship == "" || input.DeathCertificateReference == "" ||
		input.SuccessionDocumentReference == "" || input.PayoutDestination == "" {
		return ErrInvalidSuccessionClaim
	}
	if input.PayoutMethod != "BANK" && input.PayoutMethod != "NYLEPAY_WALLET" {
		return ErrInvalidSuccessionClaim
	}

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var deceasedUserID int64
	var currentStatus string
	var legalHoldAuthority string
	err = tx.QueryRowContext(ctx, `
SELECT id, account_status, COALESCE(legal_hold_authority, '')
FROM users
WHERE UPPER(account_number) = $1
FOR UPDATE`, input.TargetAccountNumber).Scan(&deceasedUserID, &currentStatus, &legalHoldAuthority)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if deceasedUserID == input.ClaimantUserID {
		return ErrInvalidSuccessionClaim
	}
	if legalHoldAuthority != "" {
		return ErrSuccessionLegalHold
	}
	if currentStatus != "ACTIVE" && currentStatus != "INACTIVE" {
		return ErrSuccessionAccountIneligible
	}
	var claimantActive bool
	if err := tx.QueryRowContext(ctx, `
SELECT email_verified AND account_status = 'ACTIVE'
FROM users WHERE id = $1`, input.ClaimantUserID).Scan(&claimantActive); err != nil {
		return err
	}
	if !claimantActive {
		return ErrSuccessionClaimantIneligible
	}
	var alreadyExists bool
	if err := tx.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM succession_claims
    WHERE deceased_user_id = $1 AND status IN ('PENDING_REVIEW', 'APPROVED')
)`, deceasedUserID).Scan(&alreadyExists); err != nil {
		return err
	}
	if alreadyExists {
		return ErrSuccessionClaimExists
	}

	var payoutAccountName string
	switch input.PayoutMethod {
	case "BANK":
		if input.BankCode == "" {
			return ErrUnverifiedBeneficiary
		}
		accountHash, hashErr := p.piiLookupHash("bank_account", input.PayoutDestination)
		if hashErr != nil {
			return hashErr
		}
		var encryptedAccountName string
		queryErr := tx.QueryRowContext(ctx, `
SELECT account_name FROM user_bank_details
WHERE user_id = $1 AND bank_code = $2 AND account_lookup_hash = $3
  AND verification_status = 'VERIFIED'
LIMIT 1`,
			input.ClaimantUserID, input.BankCode, accountHash,
		).Scan(&encryptedAccountName)
		if errors.Is(queryErr, sql.ErrNoRows) {
			return ErrUnverifiedBeneficiary
		}
		if queryErr != nil {
			return queryErr
		}
		payoutAccountName, queryErr = p.decryptPII(encryptedAccountName)
		if queryErr != nil {
			return queryErr
		}
	case "NYLEPAY_WALLET":
		var matches bool
		if err := tx.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM users WHERE id = $1 AND UPPER(account_number) = $2)`,
			input.ClaimantUserID, strings.ToUpper(input.PayoutDestination),
		).Scan(&matches); err != nil {
			return err
		}
		if !matches {
			return ErrUnverifiedBeneficiary
		}
		claimant, err := p.scanUser(tx.QueryRowContext(ctx,
			`SELECT `+userColumns+` FROM users WHERE id = $1`, input.ClaimantUserID))
		if err != nil {
			return err
		}
		payoutAccountName = claimant.FullName
	}

	encryptedRelationship, err := p.encryptPII(input.Relationship)
	if err != nil {
		return err
	}
	encryptedDeathCertificate, err := p.encryptPII(input.DeathCertificateReference)
	if err != nil {
		return err
	}
	encryptedSuccessionDocument, err := p.encryptPII(input.SuccessionDocumentReference)
	if err != nil {
		return err
	}
	encryptedDestination, err := p.encryptPII(input.PayoutDestination)
	if err != nil {
		return err
	}
	encryptedPayoutName, err := p.encryptPII(payoutAccountName)
	if err != nil {
		return err
	}

	var claimID int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO succession_claims (
    deceased_user_id, claimant_user_id, target_account_number, relationship,
    death_certificate_reference, succession_document_reference,
    payout_method, payout_destination, payout_account_name, previous_account_status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id`,
		deceasedUserID, input.ClaimantUserID, input.TargetAccountNumber,
		encryptedRelationship, encryptedDeathCertificate, encryptedSuccessionDocument,
		input.PayoutMethod, encryptedDestination, encryptedPayoutName, currentStatus,
	).Scan(&claimID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO audit_logs (user_id, event_type, description, outcome, metadata)
VALUES ($1, 'SUCCESSION_CLAIM_SUBMITTED', 'Succession claim submitted', 'SUCCESS', $2)`,
		input.ClaimantUserID, fmt.Sprintf(`{"claimId":%d,"deceasedUserId":%d}`, claimID, deceasedUserID),
	); err != nil {
		return fmt.Errorf("audit succession claim submission: %w", err)
	}
	return tx.Commit()
}

func (p *Postgres) ReviewSuccessionClaim(
	ctx context.Context,
	claimID, reviewerID int64,
	decision, notes string,
	deathCertificateVerified, successionDocumentVerified bool,
) error {
	decision = strings.ToUpper(strings.TrimSpace(decision))
	notes = strings.TrimSpace(notes)
	if claimID <= 0 || reviewerID <= 0 || notes == "" {
		return ErrInvalidSuccessionReview
	}
	if decision != "APPROVE" && decision != "REJECT" {
		return ErrInvalidSuccessionReview
	}
	if decision == "APPROVE" && (!deathCertificateVerified || !successionDocumentVerified) {
		return ErrSuccessionEvidenceUnverified
	}
	encryptedNotes, err := p.encryptPII(notes)
	if err != nil {
		return err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var deceasedUserID int64
	var status string
	if err := tx.QueryRowContext(ctx, `
SELECT deceased_user_id, status FROM succession_claims
WHERE id = $1 FOR UPDATE`, claimID).Scan(&deceasedUserID, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if status != "PENDING_REVIEW" {
		return ErrSuccessionClaimState
	}
	if decision == "APPROVE" {
		var currentStatus, legalHoldAuthority string
		if err := tx.QueryRowContext(ctx, `
SELECT account_status, COALESCE(legal_hold_authority, '')
FROM users WHERE id = $1 FOR UPDATE`, deceasedUserID).Scan(&currentStatus, &legalHoldAuthority); err != nil {
			return err
		}
		if legalHoldAuthority != "" || (currentStatus != "ACTIVE" && currentStatus != "INACTIVE") {
			return ErrSuccessionLegalHold
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE succession_claims
SET status = 'APPROVED', previous_account_status = $2,
    review_notes = $3, reviewer_user_id = $4, reviewed_at = CURRENT_TIMESTAMP
WHERE id = $1`, claimID, currentStatus, encryptedNotes, reviewerID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE users SET account_status = 'SUCCESSION_HOLD'
WHERE id = $1`, deceasedUserID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
UPDATE succession_claims
SET status = 'REJECTED', review_notes = $2,
    reviewer_user_id = $3, reviewed_at = CURRENT_TIMESTAMP
WHERE id = $1`, claimID, encryptedNotes, reviewerID); err != nil {
			return err
		}
	}
	if err := successionAudit(ctx, tx, reviewerID, "SUCCESSION_CLAIM_"+decision, claimID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) SettleSuccessionClaim(
	ctx context.Context,
	claimID, reviewerID int64,
	payoutReference string,
) error {
	payoutReference = strings.TrimSpace(payoutReference)
	if claimID <= 0 || reviewerID <= 0 || payoutReference == "" {
		return ErrInvalidSuccessionSettlement
	}
	encryptedReference, err := p.encryptPII(payoutReference)
	if err != nil {
		return err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var deceasedUserID int64
	var accountNumber string
	var status string
	if err := tx.QueryRowContext(ctx, `
SELECT deceased_user_id, target_account_number, status
FROM succession_claims WHERE id = $1 FOR UPDATE`,
		claimID,
	).Scan(&deceasedUserID, &accountNumber, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if status != "APPROVED" {
		return ErrSuccessionClaimState
	}
	var accountStatus, legalHoldAuthority string
	if err := tx.QueryRowContext(ctx, `
SELECT account_status, COALESCE(legal_hold_authority, '')
FROM users WHERE id = $1 FOR UPDATE`, deceasedUserID).Scan(&accountStatus, &legalHoldAuthority); err != nil {
		return err
	}
	if accountStatus != "SUCCESSION_HOLD" || legalHoldAuthority != "" {
		return ErrSuccessionLegalHold
	}
	var hasBalance bool
	if err := tx.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM wallets w
    JOIN wallet_balances b ON b.wallet_id = w.id
    WHERE w.user_id = $1 AND b.amount <> 0
)`, deceasedUserID).Scan(&hasBalance); err != nil {
		return err
	}
	if hasBalance {
		return ErrSuccessionBalanceNotCleared
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE issued_account_numbers
SET retired_at = COALESCE(retired_at, CURRENT_TIMESTAMP)
WHERE account_number = $1`, accountNumber); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users SET account_number = NULL, account_status = 'SUCCESSION_SETTLED'
WHERE id = $1`, deceasedUserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE succession_claims
SET status = 'SETTLED', payout_reference = $2,
    settled_by = $3, settled_at = CURRENT_TIMESTAMP
WHERE id = $1`, claimID, encryptedReference, reviewerID); err != nil {
		return err
	}
	if err := successionAudit(ctx, tx, reviewerID, "SUCCESSION_CLAIM_SETTLED", claimID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) ListSuccessionClaims(
	ctx context.Context,
	page, size int,
	status string,
) ([]SuccessionClaim, int64, error) {
	if page < 0 || size < 1 || size > 100 {
		return nil, 0, errors.New("invalid succession claim page")
	}
	status = strings.ToUpper(strings.TrimSpace(status))
	switch status {
	case "", "PENDING_REVIEW", "APPROVED", "REJECTED", "SETTLED":
	default:
		return nil, 0, ErrInvalidSuccessionStatus
	}
	var total int64
	if err := p.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM succession_claims
WHERE $1 = '' OR status = $1`, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT id, deceased_user_id, claimant_user_id, target_account_number, relationship,
       death_certificate_reference, succession_document_reference, payout_method,
       payout_destination, payout_account_name, status, COALESCE(review_notes, ''),
       reviewer_user_id, reviewed_at, COALESCE(payout_reference, ''),
       settled_by, settled_at, created_at
FROM succession_claims
WHERE $1 = '' OR status = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3`, status, size, page*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	claims := make([]SuccessionClaim, 0)
	for rows.Next() {
		claim, err := p.scanSuccessionClaim(rows)
		if err != nil {
			return nil, 0, err
		}
		claims = append(claims, claim)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return claims, total, nil
}

func (p *Postgres) SuccessionClaimsByClaimant(
	ctx context.Context,
	claimantID int64,
) ([]map[string]any, error) {
	rows, err := p.db.QueryContext(ctx, `
SELECT id, target_account_number, status, created_at, reviewed_at, settled_at
FROM succession_claims
WHERE claimant_user_id = $1
ORDER BY created_at DESC`, claimantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	claims := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var accountNumber, status string
		var createdAt time.Time
		var reviewedAt, settledAt sql.NullTime
		if err := rows.Scan(&id, &accountNumber, &status, &createdAt, &reviewedAt, &settledAt); err != nil {
			return nil, err
		}
		item := map[string]any{
			"id": id, "accountNumberMasked": maskAdminTail(accountNumber),
			"status": status, "createdAt": createdAt,
		}
		if reviewedAt.Valid {
			item["reviewedAt"] = reviewedAt.Time
		}
		if settledAt.Valid {
			item["settledAt"] = settledAt.Time
		}
		claims = append(claims, item)
	}
	return claims, rows.Err()
}

func (p *Postgres) scanSuccessionClaim(row rowScanner) (SuccessionClaim, error) {
	var claim SuccessionClaim
	var reviewerID, settledBy sql.NullInt64
	var reviewedAt, settledAt sql.NullTime
	err := row.Scan(
		&claim.ID, &claim.DeceasedUserID, &claim.ClaimantUserID, &claim.TargetAccountNumber,
		&claim.Relationship, &claim.DeathCertificateReference, &claim.SuccessionDocumentReference,
		&claim.PayoutMethod, &claim.PayoutDestination, &claim.PayoutAccountName,
		&claim.Status, &claim.ReviewNotes, &reviewerID, &reviewedAt,
		&claim.PayoutReference, &settledBy, &settledAt, &claim.CreatedAt,
	)
	if err != nil {
		return SuccessionClaim{}, err
	}
	for _, field := range []*string{
		&claim.Relationship, &claim.DeathCertificateReference,
		&claim.SuccessionDocumentReference, &claim.PayoutDestination,
		&claim.PayoutAccountName, &claim.ReviewNotes, &claim.PayoutReference,
	} {
		*field, err = p.decryptPII(*field)
		if err != nil {
			return SuccessionClaim{}, err
		}
	}
	if reviewerID.Valid {
		claim.ReviewerUserID = &reviewerID.Int64
	}
	if reviewedAt.Valid {
		claim.ReviewedAt = &reviewedAt.Time
	}
	if settledBy.Valid {
		claim.SettledBy = &settledBy.Int64
	}
	if settledAt.Valid {
		claim.SettledAt = &settledAt.Time
	}
	return claim, nil
}

func successionAudit(ctx context.Context, tx *sql.Tx, actorID int64, event string, claimID int64) error {
	metadata, err := json.Marshal(map[string]int64{"claimId": claimID})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO audit_logs (user_id, event_type, description, outcome, metadata)
VALUES ($1, $2, 'Succession claim action', 'SUCCESS', $3)`,
		actorID, event, string(metadata))
	return err
}
