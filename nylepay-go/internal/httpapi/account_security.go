package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const (
	authChallengeTTL       = 5 * time.Minute
	authChallengeRateLimit = time.Minute
)

type accountSecurityBackend interface {
	CreateAuthChallenge(context.Context, int64, string, string, time.Time, time.Time, time.Time) error
	DeleteAuthChallenge(context.Context, int64, string) error
	VerifyAuthChallenge(context.Context, int64, string, string, time.Time) (bool, error)
	ConsumeVerifiedAuthChallenge(context.Context, int64, string, time.Time, time.Time) error
	ConfirmBusinessAccess(context.Context, string, string, time.Time) (models.User, error)
	ResetPasswordWithToken(context.Context, string, string, time.Time) error
	SetOTPEnabled(context.Context, int64, bool) error
	VerifyMpesaChallenge(context.Context, int64, string, time.Time) (bool, error)
}

func (s *Server) accountSecurityBackend(w http.ResponseWriter) (accountSecurityBackend, bool) {
	backend, ok := s.backend.(accountSecurityBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Account security storage is unavailable")
		return nil, false
	}
	return backend, true
}

func (s *Server) requestBusinessAccess(w http.ResponseWriter, r *http.Request) {
	var request struct {
		FullName string `json:"fullName"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Mode     string `json:"mode"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	email, ok := normalizeSecurityEmail(request.Email)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid email format")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(request.Mode))
	if mode != "signup" && mode != "signin" {
		writeError(w, http.StatusBadRequest, "Mode must be signup or signin")
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}

	var user models.User
	existing, lookupErr := s.backend.UserByEmail(r.Context(), email)
	if mode == "signup" {
		if lookupErr == nil {
			writeError(w, http.StatusConflict, "Email already exists. Sign in instead.")
			return
		}
		if !errors.Is(lookupErr, store.ErrNotFound) {
			writeError(w, http.StatusServiceUnavailable, "Unable to process business access request")
			return
		}
		request.FullName = strings.TrimSpace(request.FullName)
		if utf8.RuneCountInString(request.FullName) < 2 || utf8.RuneCountInString(request.FullName) > 100 {
			writeError(w, http.StatusBadRequest, "Full name is required")
			return
		}
		if !validBusinessPassword(request.Password, request.FullName) {
			writeError(w, http.StatusBadRequest, "Password must be at least 8 characters and include uppercase, lowercase, number, and special symbol")
			return
		}
		passwordHash, err := bcrypt.GenerateFromPassword([]byte(request.Password), bcrypt.DefaultCost)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Unable to create account")
			return
		}
		user, err = s.backend.CreateUser(r.Context(), store.Registration{
			FullName: request.FullName, Email: email, Password: string(passwordHash),
			Currencies: walletCurrencies("KE"), AccountStatus: "PENDING_EMAIL",
		})
		if err != nil {
			if errors.Is(err, store.ErrDuplicateEmail) {
				writeError(w, http.StatusConflict, "Email already exists. Sign in instead.")
				return
			}
			writeError(w, http.StatusServiceUnavailable, "Unable to create business account")
			return
		}
	} else {
		if lookupErr != nil || bcrypt.CompareHashAndPassword([]byte(existing.Password), []byte(request.Password)) != nil {
			writeError(w, http.StatusUnauthorized, "Email or password is wrong. Try again or change password.")
			return
		}
		if !strings.EqualFold(existing.AccountStatus, "ACTIVE") &&
			!strings.EqualFold(existing.AccountStatus, "PENDING_EMAIL") {
			writeError(w, http.StatusLocked, "Account is not available for business access")
			return
		}
		user = existing
	}

	code, err := randomSecurityCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create verification code")
		return
	}
	now := time.Now().UTC()
	purpose := "BUSINESS_ACCESS"
	if err := securityBackend.CreateAuthChallenge(
		r.Context(), user.ID, purpose, s.challengeDigest(user.ID, purpose, code),
		now.Add(10*time.Minute), now, now.Add(-authChallengeRateLimit),
	); err != nil {
		s.writeChallengeError(w, err)
		return
	}
	if s.securityEmail == nil {
		_ = securityBackend.DeleteAuthChallenge(r.Context(), user.ID, purpose)
		writeError(w, http.StatusServiceUnavailable, "Business verification email is not configured")
		return
	}
	if err := s.securityEmail.SendBusinessAccessVerification(r.Context(), user.Email, user.FullName, code); err != nil {
		_ = securityBackend.DeleteAuthChallenge(r.Context(), user.ID, purpose)
		log.Printf("business verification email delivery failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusServiceUnavailable, "Unable to send confirmation email. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Confirmation email sent", map[string]any{
		"email": user.Email, "expiresIn": "10 minutes", "requiresEmailConfirmation": true,
	}))
}

func (s *Server) confirmBusinessAccess(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	email, validEmail := normalizeSecurityEmail(request.Email)
	if !validEmail || len(request.Code) != 6 || !allDigits(request.Code) {
		writeError(w, http.StatusBadRequest, "Email and a valid 6-digit verification code are required")
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}
	user, err := s.backend.UserByEmail(r.Context(), email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid or expired verification code")
		return
	}
	confirmedUser, err := securityBackend.ConfirmBusinessAccess(
		r.Context(), email, s.challengeDigest(user.ID, "BUSINESS_ACCESS", request.Code), time.Now().UTC(),
	)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "Invalid or expired verification code")
			return
		}
		writeError(w, http.StatusServiceUnavailable, "Unable to confirm business access")
		return
	}
	if !strings.EqualFold(confirmedUser.AccountStatus, "ACTIVE") {
		writeError(w, http.StatusLocked, "Account is not available for sign-in")
		return
	}
	tokens, err := s.issueAuthTokens(r.Context(), confirmedUser)
	if err != nil {
		log.Printf("create authentication session for user %d: %v", confirmedUser.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to complete sign-in")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Email confirmed", map[string]any{
		"userId": confirmedUser.ID, "email": confirmedUser.Email, "fullName": confirmedUser.FullName,
		"token": tokens["token"], "accessToken": tokens["accessToken"],
		"refreshToken": tokens["refreshToken"], "expiresIn": tokens["expiresIn"],
		"accountNumber": confirmedUser.AccountNumber, "emailVerified": confirmedUser.EmailVerified,
	}))
}

func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Email string `json:"email"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	email, validEmail := normalizeSecurityEmail(request.Email)
	if !validEmail {
		writeError(w, http.StatusBadRequest, "A valid email address is required")
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}
	user, err := s.backend.UserByEmail(r.Context(), email)
	if err == nil {
		token, tokenErr := randomResetToken()
		if tokenErr != nil {
			writeError(w, http.StatusInternalServerError, "Unable to create password reset")
			return
		}
		now := time.Now().UTC()
		purpose := "PASSWORD_RESET"
		if err := securityBackend.CreateAuthChallenge(
			r.Context(), user.ID, purpose, resetTokenDigest(token),
			now.Add(20*time.Minute), now, now.Add(-authChallengeRateLimit),
		); err != nil {
			if !errors.Is(err, store.ErrChallengeRateLimited) {
				log.Printf("password reset challenge creation failed for user %d: %v", user.ID, err)
			}
		} else if s.securityEmail == nil {
			_ = securityBackend.DeleteAuthChallenge(r.Context(), user.ID, purpose)
			log.Printf("password reset email is not configured for user %d", user.ID)
		} else {
			resetURL := s.businessWebURL + "/reset-password?token=" + url.QueryEscape(token)
			if err := s.securityEmail.SendPasswordReset(r.Context(), user.Email, user.FullName, resetURL); err != nil {
				_ = securityBackend.DeleteAuthChallenge(r.Context(), user.ID, purpose)
				log.Printf("password reset email delivery failed for user %d: %v", user.ID, err)
			}
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		log.Printf("password reset lookup failed: %v", err)
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("If an account exists for that email, password reset instructions will be sent.", nil))
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token       string `json:"token"`
		NewPassword string `json:"newPassword"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	token := strings.TrimSpace(request.Token)
	password := request.NewPassword
	if token == "" || !validBusinessPassword(password, "") {
		writeError(w, http.StatusBadRequest, "A valid reset token and strong new password are required")
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusBadRequest, "New password is invalid")
		return
	}
	err = securityBackend.ResetPasswordWithToken(
		r.Context(), resetTokenDigest(token), string(passwordHash), time.Now().UTC(),
	)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "Invalid token or token expired")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to reset password")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Password reset successfully", nil))
}

func (s *Server) verifyMpesa(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	if user.MpesaNumber == "" {
		writeError(w, http.StatusBadRequest, "Save an M-Pesa number before verifying it")
		return
	}
	var request struct {
		VerificationCode string `json:"verificationCode"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	code := request.VerificationCode
	if len(code) != 6 || !allDigits(code) {
		writeError(w, http.StatusBadRequest, "A valid 6-digit verification code is required")
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}
	verified, err := securityBackend.VerifyMpesaChallenge(
		r.Context(), user.ID, s.challengeDigest(user.ID, "MPESA_VERIFICATION", code), time.Now().UTC(),
	)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify M-Pesa number")
		return
	}
	if !verified {
		writeError(w, http.StatusBadRequest, "Invalid or expired verification code")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("M-Pesa number verified successfully", map[string]any{
		"mpesaVerified": true,
	}))
}

func (s *Server) requestOTP(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	purpose, ok := normalizeOTPPurpose(r.URL.Query().Get("purpose"), false)
	if !ok {
		writeError(w, http.StatusBadRequest, "Unsupported OTP purpose")
		return
	}
	if err := s.issueOTP(r.Context(), user, purpose); err != nil {
		switch {
		case errors.Is(err, store.ErrChallengeRateLimited):
			s.writeChallengeError(w, err)
		case s.securityEmail == nil:
			writeError(w, http.StatusServiceUnavailable, "OTP email delivery is not configured")
		default:
			log.Printf("OTP delivery failed for user %d: %v", user.ID, err)
			writeError(w, http.StatusServiceUnavailable, "Unable to send OTP. Please try again later.")
		}
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("OTP sent successfully", map[string]any{
		"status": "OTP_SENT", "purpose": purpose, "expiresInSeconds": int64(authChallengeTTL.Seconds()),
	}))
}

func (s *Server) verifyOTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		OTP string `json:"otp"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	userID, err := strconv.ParseInt(r.URL.Query().Get("userId"), 10, 64)
	if err != nil || userID < 1 {
		writeError(w, http.StatusBadRequest, "A valid userId is required")
		return
	}
	purpose, ok := normalizeOTPPurpose(r.URL.Query().Get("purpose"), true)
	code := request.OTP
	if !ok || len(code) != 6 || !allDigits(code) {
		writeError(w, http.StatusBadRequest, "A valid OTP and purpose are required")
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}

	var user models.User
	if purpose == "LOGIN" {
		user, err = s.backend.UserByID(r.Context(), userID)
		if err != nil || !user.OTPEnabled || !strings.EqualFold(user.AccountStatus, "ACTIVE") {
			writeError(w, http.StatusBadRequest, "Invalid or expired OTP")
			return
		}
	} else {
		user, ok = s.authenticatedQueryUser(w, r)
		if !ok {
			return
		}
		if user.ID != userID {
			writeError(w, http.StatusForbidden, "Access denied.")
			return
		}
	}

	challengePurpose := "OTP_" + purpose
	valid, err := securityBackend.VerifyAuthChallenge(
		r.Context(), user.ID, challengePurpose,
		s.challengeDigest(user.ID, challengePurpose, code), time.Now().UTC(),
	)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify OTP")
		return
	}
	if !valid {
		writeError(w, http.StatusBadRequest, "Invalid or expired OTP")
		return
	}
	response := map[string]any{"verified": true, "purpose": purpose}
	if purpose == "LOGIN" {
		if err := s.backend.ResetLoginFailures(r.Context(), user.ID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "Unable to complete sign-in")
			return
		}
		tokens, err := s.issueAuthTokens(r.Context(), user)
		if err != nil {
			log.Printf("create authentication session for user %d: %v", user.ID, err)
			writeError(w, http.StatusInternalServerError, "Unable to complete sign-in")
			return
		}
		response["token"] = tokens["token"]
		response["accessToken"] = tokens["accessToken"]
		response["refreshToken"] = tokens["refreshToken"]
		response["expiresIn"] = tokens["expiresIn"]
		response["userId"] = user.ID
		response["email"] = user.Email
		response["fullName"] = user.FullName
		response["accountNumber"] = user.AccountNumber
	}
	writeJSON(w, http.StatusOK, dto.Ok("OTP verified successfully", response))
}

func (s *Server) enableOTP(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	if user.OTPEnabled {
		writeJSON(w, http.StatusOK, dto.Ok[any]("2FA is already enabled", nil))
		return
	}
	s.setOTPEnabled(w, r, user, true, "ENABLE_2FA")
}

func (s *Server) disableOTP(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	if !user.OTPEnabled {
		writeJSON(w, http.StatusOK, dto.Ok[any]("2FA is already disabled", nil))
		return
	}
	s.setOTPEnabled(w, r, user, false, "DISABLE_2FA")
}

func (s *Server) setOTPEnabled(w http.ResponseWriter, r *http.Request, user models.User, enabled bool, purpose string) {
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}
	now := time.Now().UTC()
	if err := securityBackend.ConsumeVerifiedAuthChallenge(
		r.Context(), user.ID, "OTP_"+purpose, now, now.Add(-authChallengeTTL),
	); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "Verify an OTP for this action first")
			return
		}
		writeError(w, http.StatusServiceUnavailable, "Unable to update 2FA settings")
		return
	}
	if err := securityBackend.SetOTPEnabled(r.Context(), user.ID, enabled); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to update 2FA settings")
		return
	}
	message := "2FA has been disabled for your account"
	if enabled {
		message = "2FA has been enabled for your account"
	}
	writeJSON(w, http.StatusOK, dto.Ok(message, map[string]any{"otpEnabled": enabled}))
}

func (s *Server) requireStepUpOTP(w http.ResponseWriter, r *http.Request, user models.User, purpose string) bool {
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return false
	}
	now := time.Now().UTC()
	err := securityBackend.ConsumeVerifiedAuthChallenge(
		r.Context(), user.ID, "OTP_"+purpose, now, now.Add(-authChallengeTTL),
	)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusForbidden, "Verify an emailed OTP for this action first")
		return false
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify step-up authentication")
		return false
	}
	return true
}

func (s *Server) issueOTP(ctx context.Context, user models.User, purpose string) error {
	if s.securityEmail == nil {
		return errors.New("OTP email delivery is not configured")
	}
	code, err := randomSecurityCode()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	challengePurpose := "OTP_" + purpose
	securityBackend, ok := s.backend.(accountSecurityBackend)
	if !ok {
		return errors.New("account security storage is unavailable")
	}
	if err := securityBackend.CreateAuthChallenge(
		ctx, user.ID, challengePurpose, s.challengeDigest(user.ID, challengePurpose, code),
		now.Add(authChallengeTTL), now, now.Add(-authChallengeRateLimit),
	); err != nil {
		return err
	}
	displayPurpose := strings.ReplaceAll(strings.ToLower(purpose), "_", " ")
	if err := s.securityEmail.SendSecurityCode(ctx, user.Email, user.FullName, displayPurpose, code); err != nil {
		_ = securityBackend.DeleteAuthChallenge(ctx, user.ID, challengePurpose)
		return err
	}
	return nil
}

func (s *Server) authenticatedQueryUser(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return models.User{}, false
	}
	userID, err := strconv.ParseInt(r.URL.Query().Get("userId"), 10, 64)
	if err != nil || userID < 1 {
		writeError(w, http.StatusBadRequest, "A valid userId is required")
		return models.User{}, false
	}
	if userID != user.ID {
		writeError(w, http.StatusForbidden, "Access denied.")
		return models.User{}, false
	}
	return user, true
}

func (s *Server) challengeDigest(userID int64, purpose, code string) string {
	mac := hmac.New(sha256.New, s.jwtSecret)
	_, _ = fmt.Fprintf(mac, "%d\x00%s\x00%s", userID, purpose, code)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) writeChallengeError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrChallengeRateLimited) {
		writeError(w, http.StatusTooManyRequests, "A code was recently sent. Please wait before requesting another.")
		return
	}
	log.Printf("account security challenge operation failed: %v", err)
	writeError(w, http.StatusServiceUnavailable, "Unable to process verification code")
}

func normalizeSecurityEmail(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	address, err := mail.ParseAddress(raw)
	if err != nil || address.Address != raw {
		return "", false
	}
	return strings.ToLower(raw), true
}

func validBusinessPassword(password, fullName string) bool {
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 {
		return false
	}
	var upper, lower, digit, special bool
	for _, character := range password {
		switch {
		case character >= 'A' && character <= 'Z':
			upper = true
		case character >= 'a' && character <= 'z':
			lower = true
		case character >= '0' && character <= '9':
			digit = true
		default:
			special = true
		}
	}
	if !upper || !lower || !digit || !special {
		return false
	}
	fields := strings.Fields(fullName)
	if len(fields) == 0 {
		return true
	}
	firstName := strings.ToLower(fields[0])
	return !strings.Contains(strings.ToLower(password), firstName)
}

func normalizeOTPPurpose(raw string, allowLogin bool) (string, bool) {
	purpose := strings.ToUpper(strings.TrimSpace(raw))
	allowed := map[string]bool{
		"WITHDRAWAL": true, "LOCAL_PAYMENT": true, "PROFILE_UPDATE": true,
		"ENABLE_2FA": true, "DISABLE_2FA": true,
		"PRODUCTION_CREDENTIALS": true, "SETTLEMENT_ACCOUNT": true,
	}
	if allowLogin {
		allowed["LOGIN"] = true
	}
	return purpose, allowed[purpose]
}

func randomSecurityCode() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", errors.New("secure verification code could not be generated")
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

func randomResetToken() (string, error) {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return "", errors.New("secure reset token could not be generated")
	}
	return hex.EncodeToString(token), nil
}

func resetTokenDigest(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func allDigits(value string) bool {
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return value != ""
}
