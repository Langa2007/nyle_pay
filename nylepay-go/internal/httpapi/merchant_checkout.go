package httpapi

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

//go:embed checkout_assets/*
var checkoutAssets embed.FS

type merchantCheckoutBackend interface {
	RegisterMerchant(context.Context, models.Merchant) (models.Merchant, error)
	MerchantByUserID(context.Context, int64) (models.Merchant, error)
	UpdateMerchantSettlementAccount(context.Context, int64, string, string, string, string, string) error
	CreateMerchantCheckoutSession(context.Context, models.CheckoutSession) (models.CheckoutSession, error)
	MerchantCheckoutSessions(context.Context, int64) ([]models.CheckoutSession, error)
	CheckoutSessionByReference(context.Context, string) (models.CheckoutSession, string, error)
	CheckoutSessionByProviderIntentID(context.Context, string) (models.CheckoutSession, error)
	UpdateCheckoutPaymentDetails(context.Context, string, string, string, string) error
	SetCheckoutProviderIntent(context.Context, string, string, string) error
	ExpireCheckoutSession(context.Context, string) error
	CheckoutWalletPayment(context.Context, string, int64) (models.CheckoutSession, error)
	InitiateMerchantRefund(context.Context, int64, int64, *decimal.Decimal, string) (models.Refund, error)
	ActivateMerchant(context.Context, int64) (models.Merchant, error)
}

type merchantRegistrationRequest struct {
	BusinessName  string `json:"businessName"`
	BusinessEmail string `json:"businessEmail"`
	WebhookURL    string `json:"webhookUrl"`
}

type paymentLinkRequest struct {
	Amount        decimal.Decimal `json:"amount"`
	Currency      string          `json:"currency"`
	Description   string          `json:"description"`
	RedirectURL   string          `json:"redirectUrl"`
	ExpiryMinutes *int            `json:"expiryMinutes"`
}

type settlementAccountRequest struct {
	Type          string `json:"type"`
	Phone         string `json:"phone"`
	BankName      string `json:"bankName"`
	AccountNumber string `json:"accountNumber"`
	Currency      string `json:"currency"`
}

type checkoutPaymentRequest struct {
	Method string `json:"method"`
	Phone  string `json:"phone"`
	Email  string `json:"email"`
	UserID *int64 `json:"userId"`
}

type refundRequest struct {
	TransactionID int64            `json:"transactionId"`
	Amount        *decimal.Decimal `json:"amount"`
	Reason        string           `json:"reason"`
}

var checkoutCurrencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
var checkoutPhonePattern = regexp.MustCompile(`^2547[0-9]{8}$`)

func (s *Server) merchantCheckoutStore(w http.ResponseWriter) (merchantCheckoutBackend, bool) {
	backend, ok := s.backend.(merchantCheckoutBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Merchant checkout storage is not configured")
		return nil, false
	}
	return backend, true
}

func (s *Server) registerMerchant(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request merchantRegistrationRequest
	if !decodeBody(w, r, &request) {
		return
	}
	request.BusinessName = strings.TrimSpace(request.BusinessName)
	request.BusinessEmail = strings.TrimSpace(request.BusinessEmail)
	request.WebhookURL = strings.TrimSpace(request.WebhookURL)
	if request.BusinessName == "" {
		writeError(w, http.StatusBadRequest, "businessName is required")
		return
	}
	if request.BusinessEmail != "" {
		address, err := mail.ParseAddress(request.BusinessEmail)
		if err != nil || address.Address != request.BusinessEmail {
			writeError(w, http.StatusBadRequest, "businessEmail must be a valid email address")
			return
		}
	}
	if len([]byte(s.encryptionSecretKey)) < 32 {
		writeError(w, http.StatusServiceUnavailable, "A 32-byte encryption key is required for merchant credentials")
		return
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	publicKey, err := randomCredential("npy_pub_")
	if err != nil {
		log.Printf("merchant public key generation failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to create merchant credentials")
		return
	}
	secretKey, err := randomCredential("npy_sec_")
	if err != nil {
		log.Printf("merchant secret key generation failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to create merchant credentials")
		return
	}
	webhookSecret, err := randomCredential("")
	if err != nil {
		log.Printf("merchant webhook secret generation failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to create merchant credentials")
		return
	}
	encryptedSecret, err := secretstore.EncryptAESGCM(s.encryptionSecretKey, []byte(secretKey))
	if err != nil {
		log.Printf("merchant secret encryption failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to protect merchant credentials")
		return
	}
	merchant, err := backend.RegisterMerchant(r.Context(), models.Merchant{
		UserID: user.ID, BusinessName: request.BusinessName, BusinessEmail: request.BusinessEmail,
		WebhookURL: request.WebhookURL, WebhookSecret: webhookSecret, PublicKey: publicKey,
		EncryptedSecretKey: encryptedSecret,
	})
	if err != nil {
		if errors.Is(err, store.ErrMerchantAlreadyRegistered) {
			writeError(w, http.StatusConflict, "User already has a merchant account")
			return
		}
		log.Printf("merchant registration failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to register merchant")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Merchant registered", map[string]any{
		"merchantId": merchant.ID, "publicKey": merchant.PublicKey, "secretKey": secretKey,
		"webhookSecret": webhookSecret, "status": merchant.Status,
		"message": "Keep your secretKey safe. It will not be shown again.",
	}))
}

func (s *Server) merchantProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	merchant, err := backend.MerchantByUserID(r.Context(), user.ID)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to load merchant profile")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"merchantId": merchant.ID, "businessName": merchant.BusinessName,
		"businessEmail": merchant.BusinessEmail, "publicKey": merchant.PublicKey,
		"status": merchant.Status, "kycStatus": merchant.KycStatus,
		"feePercent": merchant.FeePercent, "pendingSettlement": merchant.PendingSettlement,
		"settlementCurrency": merchant.SettlementCurrency,
		"settlementPhone":    merchant.SettlementPhone, "webhookUrl": merchant.WebhookURL,
	})
}

func (s *Server) createMerchantPaymentLink(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request paymentLinkRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if request.Amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "amount must be greater than zero")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(request.Currency))
	if currency == "" {
		currency = "KES"
	}
	if !checkoutCurrencyPattern.MatchString(currency) {
		writeError(w, http.StatusBadRequest, "currency must be a three-letter code")
		return
	}
	description := strings.TrimSpace(request.Description)
	if description == "" {
		description = "NylePay Payment"
	}
	redirectURL := strings.TrimSpace(request.RedirectURL)
	if redirectURL != "" {
		parsed, err := url.ParseRequestURI(redirectURL)
		if err != nil || !parsed.IsAbs() ||
			(parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			writeError(w, http.StatusBadRequest, "redirectUrl must be an absolute HTTP or HTTPS URL")
			return
		}
	}
	expiryMinutes := 60
	if request.ExpiryMinutes != nil {
		expiryMinutes = *request.ExpiryMinutes
	}
	if expiryMinutes < 1 || expiryMinutes > 10080 {
		writeError(w, http.StatusBadRequest, "expiryMinutes must be between 1 and 10080")
		return
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	merchant, err := backend.MerchantByUserID(r.Context(), user.ID)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to load merchant account")
		return
	}
	reference, err := randomCredential("")
	if err != nil {
		log.Printf("checkout reference generation failed for merchant %d: %v", merchant.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to create payment link")
		return
	}
	reference = "NPY-LNK-" + strings.ToUpper(reference[:16])
	now := time.Now()
	session, err := backend.CreateMerchantCheckoutSession(r.Context(), models.CheckoutSession{
		MerchantID: merchant.ID, Amount: request.Amount, Currency: currency,
		Description: description, Reference: reference, RedirectURL: redirectURL,
		CallbackURL: merchant.WebhookURL, Status: "PENDING", CreatedAt: now,
		ExpiresAt: timePointer(now.Add(time.Duration(expiryMinutes) * time.Minute)),
	})
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to create payment link")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Payment link created", map[string]any{
		"sessionId": session.ID, "reference": session.Reference,
		"paymentUrl": s.checkoutDomain + "/checkout/" + url.PathEscape(session.Reference),
		"amount":     session.Amount, "currency": session.Currency,
		"expiresAt": session.ExpiresAt.Format(time.RFC3339),
	}))
}

func timePointer(value time.Time) *time.Time {
	return &value
}

func (s *Server) merchantPayments(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	merchant, err := backend.MerchantByUserID(r.Context(), user.ID)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to load merchant account")
		return
	}
	sessions, err := backend.MerchantCheckoutSessions(r.Context(), merchant.ID)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to load merchant payments")
		return
	}
	result := make([]map[string]any, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, map[string]any{
			"id": session.ID, "reference": session.Reference, "amount": session.Amount,
			"currency": session.Currency, "status": session.Status,
			"description": session.Description, "createdAt": session.CreatedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) refundMerchantPayment(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request refundRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if request.TransactionID <= 0 {
		writeError(w, http.StatusBadRequest, "transactionId is required")
		return
	}
	if request.Amount != nil && request.Amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "amount must be greater than zero")
		return
	}
	reason := strings.TrimSpace(request.Reason)
	if reason == "" {
		reason = "CUSTOMER_REQUEST"
	}
	if len(reason) > 255 {
		writeError(w, http.StatusBadRequest, "reason must be 255 characters or fewer")
		return
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	merchant, err := backend.MerchantByUserID(r.Context(), user.ID)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to load merchant account")
		return
	}
	refund, err := backend.InitiateMerchantRefund(
		r.Context(), merchant.ID, request.TransactionID, request.Amount, reason)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to process refund")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"refundId": refund.ID, "status": refund.Status, "amount": refund.Amount,
		"currency": refund.Currency, "refundRef": refund.ProviderRefundID,
	})
}

func (s *Server) updateMerchantSettlementAccount(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request settlementAccountRequest
	if !decodeBody(w, r, &request) {
		return
	}
	accountType := strings.ToUpper(strings.TrimSpace(request.Type))
	if accountType == "" {
		accountType = "MPESA"
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	switch accountType {
	case "MPESA":
		phone := strings.TrimSpace(request.Phone)
		if !checkoutPhonePattern.MatchString(phone) {
			writeError(w, http.StatusBadRequest, "Invalid M-Pesa number. Use format: 2547XXXXXXXX")
			return
		}
		if !s.requireStepUpOTP(w, r, user, "SETTLEMENT_ACCOUNT") {
			return
		}
		if err := backend.UpdateMerchantSettlementAccount(r.Context(), user.ID, accountType, phone, "", "", "KES"); err != nil {
			writeMerchantStoreError(w, err, "Unable to update settlement account")
			return
		}
	case "BANK":
		bankName, accountNumber := strings.TrimSpace(request.BankName), strings.TrimSpace(request.AccountNumber)
		currency := strings.ToUpper(strings.TrimSpace(request.Currency))
		if bankName == "" || accountNumber == "" {
			writeError(w, http.StatusBadRequest, "bankName and accountNumber are required")
			return
		}
		if currency == "" {
			currency = "KES"
		}
		if !checkoutCurrencyPattern.MatchString(currency) {
			writeError(w, http.StatusBadRequest, "currency must be a three-letter code")
			return
		}
		if !s.requireStepUpOTP(w, r, user, "SETTLEMENT_ACCOUNT") {
			return
		}
		if err := backend.UpdateMerchantSettlementAccount(
			r.Context(), user.ID, accountType, "", bankName, accountNumber, currency); err != nil {
			writeMerchantStoreError(w, err, "Unable to update settlement account")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "type must be MPESA or BANK")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "Settlement account updated successfully.", "type": accountType,
	})
}

func (s *Server) activateMerchant(w http.ResponseWriter, r *http.Request) {
	merchantID, err := strconv.ParseInt(r.PathValue("merchantId"), 10, 64)
	if err != nil || merchantID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid merchant ID")
		return
	}
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	merchant, err := backend.ActivateMerchant(r.Context(), merchantID)
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to activate merchant")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"merchantId": merchant.ID, "status": merchant.Status,
	})
}

func (s *Server) getCheckoutSession(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	session, merchantName, err := backend.CheckoutSessionByReference(r.Context(), r.PathValue("reference"))
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to load payment details")
		return
	}
	if session.Status == "COMPLETED" {
		writeJSON(w, http.StatusOK, dto.Ok("Payment already completed", map[string]any{
			"status": "COMPLETED", "reference": session.Reference,
		}))
		return
	}
	if session.Status == "EXPIRED" ||
		(session.ExpiresAt != nil && time.Now().After(*session.ExpiresAt)) {
		if err := backend.ExpireCheckoutSession(r.Context(), session.Reference); err != nil {
			writeMerchantStoreError(w, err, "Unable to expire payment link")
			return
		}
		writeJSON(w, http.StatusBadRequest, dto.Err("This payment link has expired. Please contact the merchant for a new link."))
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Session loaded", map[string]any{
		"reference": session.Reference, "amount": session.Amount, "currency": session.Currency,
		"description": session.Description, "merchantName": merchantName, "status": session.Status,
		"expiresAt": formattedTime(session.ExpiresAt), "redirectUrl": session.RedirectURL,
	}))
}

func (s *Server) initiateCheckoutPayment(w http.ResponseWriter, r *http.Request) {
	var request checkoutPaymentRequest
	if !decodeBody(w, r, &request) {
		return
	}
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if method == "" {
		method = "MPESA"
	}
	if method != "MPESA" && method != "CARD" && method != "NYLEPAY_WALLET" {
		writeJSON(w, http.StatusBadRequest, dto.Err("Unsupported payment method: "+method))
		return
	}
	var walletUser models.User
	if method == "NYLEPAY_WALLET" {
		var ok bool
		walletUser, ok = s.checkoutAuthenticatedUser(w, r)
		if !ok {
			return
		}
		if request.UserID == nil || *request.UserID != walletUser.ID {
			writeError(w, http.StatusForbidden, "Authenticated user does not match the wallet account")
			return
		}
	}
	reference := r.PathValue("reference")
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	session, _, err := backend.CheckoutSessionByReference(r.Context(), reference)
	if err != nil {
		writeMerchantStoreError(w, err, "Payment link not found")
		return
	}
	if session.Status != "PENDING" {
		writeJSON(w, http.StatusBadRequest, dto.Err("This payment link is no longer active (status: "+session.Status+")."))
		return
	}
	if session.ExpiresAt != nil && time.Now().After(*session.ExpiresAt) {
		if err := backend.ExpireCheckoutSession(r.Context(), reference); err != nil {
			writeMerchantStoreError(w, err, "Unable to expire payment link")
			return
		}
		writeJSON(w, http.StatusBadRequest, dto.Err("This payment link has expired."))
		return
	}
	if method == "MPESA" {
		request.Phone = strings.TrimSpace(request.Phone)
		if !checkoutPhonePattern.MatchString(request.Phone) {
			writeJSON(w, http.StatusBadRequest, dto.Err("Please enter a valid Safaricom number (format: 2547XXXXXXXX)."))
			return
		}
		if !strings.EqualFold(session.Currency, "KES") {
			writeJSON(w, http.StatusBadRequest, dto.Err("M-Pesa checkout requires KES currency."))
			return
		}
		if !session.Amount.Equal(session.Amount.Truncate(0)) {
			writeJSON(w, http.StatusBadRequest, dto.Err("M-Pesa checkout requires a whole-shilling amount."))
			return
		}
	}
	if method == "CARD" {
		address, err := mail.ParseAddress(strings.TrimSpace(request.Email))
		if err != nil || address.Address != strings.TrimSpace(request.Email) {
			writeJSON(w, http.StatusBadRequest, dto.Err("A valid email address is required for card payment."))
			return
		}
	}
	if err := backend.UpdateCheckoutPaymentDetails(
		r.Context(), reference, method, strings.TrimSpace(request.Email), request.Phone); err != nil {
		writeMerchantStoreError(w, err, "Payment link is no longer active")
		return
	}

	switch method {
	case "MPESA":
		if s.mpesa == nil {
			writeJSON(w, http.StatusServiceUnavailable, dto.Err("M-Pesa checkout is not configured"))
			return
		}
		amount := session.Amount.Ceil()
		result, err := s.mpesa.InitiateSTKPush(r.Context(), request.Phone, amount, reference)
		if err != nil {
			log.Printf("checkout M-Pesa initiation failed for reference %s: %v", reference, err)
			writeJSON(w, http.StatusBadGateway, dto.Err("Payment could not be initiated. Please try again."))
			return
		}
		intentID := mpesaString(result["CheckoutRequestID"])
		responseCode := mpesaString(result["ResponseCode"])
		if (responseCode != "" && responseCode != "0") || intentID == "" {
			writeJSON(w, http.StatusBadGateway, dto.Err("Payment could not be initiated. Please try again."))
			return
		}
		if err := backend.SetCheckoutProviderIntent(r.Context(), reference, "MPESA", intentID); err != nil {
			log.Printf("checkout M-Pesa intent persistence failed for reference %s: %v", reference, err)
			writeJSON(w, http.StatusInternalServerError, dto.Err("Unable to record M-Pesa payment request"))
			return
		}
		writeJSON(w, http.StatusOK, dto.Ok(
			"M-Pesa payment request sent. Please check your phone and enter your PIN.",
			map[string]any{"method": "MPESA", "reference": reference, "message": "Check your phone for an M-Pesa prompt."},
		))
	case "CARD":
		if strings.TrimSpace(s.paystackPublicKey) == "" {
			writeJSON(w, http.StatusServiceUnavailable, dto.Err("Card checkout is not configured"))
			return
		}
		if err := backend.SetCheckoutProviderIntent(r.Context(), reference, "PAYSTACK", ""); err != nil {
			writeMerchantStoreError(w, err, "Payment link is no longer active")
			return
		}
		minorUnits := session.Amount.Mul(decimal.NewFromInt(100))
		amount := minorUnits.IntPart()
		if !decimal.NewFromInt(amount).Equal(minorUnits) {
			writeJSON(w, http.StatusBadRequest, dto.Err("Payment amount is outside supported limits"))
			return
		}
		writeJSON(w, http.StatusOK, dto.Ok("Proceed to card payment", map[string]any{
			"method": "CARD", "reference": reference, "email": strings.TrimSpace(request.Email),
			"amount": amount, "currency": session.Currency,
		}))
	case "NYLEPAY_WALLET":
		paidSession, err := backend.CheckoutWalletPayment(r.Context(), reference, walletUser.ID)
		if err != nil {
			writeMerchantStoreError(w, err, "Payment could not be completed")
			return
		}
		writeJSON(w, http.StatusOK, dto.Ok("Payment successful!", map[string]any{
			"method": "NYLEPAY_WALLET", "reference": reference, "status": paidSession.Status,
		}))
	}
}

func (s *Server) getCheckoutStatus(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.merchantCheckoutStore(w)
	if !ok {
		return
	}
	session, _, err := backend.CheckoutSessionByReference(r.Context(), r.PathValue("reference"))
	if err != nil {
		writeMerchantStoreError(w, err, "Unable to check status")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Status retrieved", map[string]any{
		"reference": session.Reference, "status": session.Status,
	}))
}

func (s *Server) checkoutAuthenticatedUser(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	header := strings.Fields(r.Header.Get("Authorization"))
	if len(header) != 2 || !strings.EqualFold(header[0], "Bearer") {
		writeError(w, http.StatusUnauthorized, "Authentication required.")
		return models.User{}, false
	}
	claims, err := auth.Parse(s.jwtSecret, header[1])
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Authentication required.")
		return models.User{}, false
	}
	user, err := s.backend.UserByEmail(r.Context(), claims.Subject)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Authentication required.")
		return models.User{}, false
	}
	return user, true
}

func (s *Server) checkoutPage(w http.ResponseWriter, r *http.Request) {
	reference := strings.TrimSpace(r.PathValue("reference"))
	if reference == "" || reference == "index.html" {
		writeError(w, http.StatusBadRequest, "Payment reference is required")
		return
	}
	http.Redirect(w, r, "/checkout/index.html?ref="+url.QueryEscape(reference), http.StatusFound)
}

func (s *Server) checkoutIndex(w http.ResponseWriter, r *http.Request) {
	page, err := fs.ReadFile(checkoutAssets, "checkout_assets/index.html")
	if err != nil {
		log.Printf("checkout page asset read failed: %v", err)
		http.Error(w, "Checkout page is unavailable", http.StatusInternalServerError)
		return
	}
	publicKey, err := json.Marshal(s.paystackPublicKey)
	if err != nil {
		log.Printf("checkout public key encoding failed: %v", err)
		http.Error(w, "Checkout page is unavailable", http.StatusInternalServerError)
		return
	}
	if s.paystackPublicKey != "" {
		script := []byte("<script>window.PAYSTACK_PUBLIC_KEY = " + string(publicKey) + ";</script>\n</head>")
		page = bytes.Replace(page, []byte("</head>"), script, 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}

func (s *Server) checkoutAsset(w http.ResponseWriter, r *http.Request) {
	name := path.Base(r.URL.Path)
	switch name {
	case "checkout.js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case "checkout.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	asset, err := fs.ReadFile(checkoutAssets, "checkout_assets/"+name)
	if err != nil {
		log.Printf("checkout asset %q read failed: %v", name, err)
		http.Error(w, "Checkout asset is unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(asset)
}

func formattedTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format(time.RFC3339)
}

func writeMerchantStoreError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "Resource not found")
	case errors.Is(err, store.ErrMerchantAlreadyRegistered):
		writeError(w, http.StatusConflict, "User already has a merchant account")
	case errors.Is(err, store.ErrProviderRefundUnavailable):
		writeError(w, http.StatusServiceUnavailable, "Refunds for this payment provider are not available yet")
	case errors.Is(err, store.ErrMerchantPaymentNotRefundable):
		writeError(w, http.StatusBadRequest, "Transaction is not a refundable payment for this merchant")
	case errors.Is(err, store.ErrInsufficientFunds):
		writeError(w, http.StatusBadRequest, "Insufficient balance to complete this operation")
	case errors.Is(err, store.ErrCheckoutNotActive):
		writeError(w, http.StatusBadRequest, "This payment link is no longer active")
	case errors.Is(err, store.ErrCheckoutExpired):
		writeError(w, http.StatusBadRequest, "This payment link has expired")
	case errors.Is(err, store.ErrCheckoutCurrencyMismatch):
		writeError(w, http.StatusBadRequest, "Wallet checkout currency must match the merchant settlement currency")
	case errors.Is(err, store.ErrInvalidRefundAmount):
		writeError(w, http.StatusBadRequest, "Refund amount exceeds the remaining refundable amount")
	case errors.Is(err, store.ErrRefundTransactionNotCompleted):
		writeError(w, http.StatusBadRequest, "Only completed transactions can be refunded")
	case errors.Is(err, store.ErrInactiveAccount):
		writeError(w, http.StatusForbidden, "Account cannot initiate this operation")
	default:
		log.Printf("%s: %v", fallback, err)
		writeError(w, http.StatusInternalServerError, fallback)
	}
}
