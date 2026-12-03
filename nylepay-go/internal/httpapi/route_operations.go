package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/routing"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type routeExecutionBackend interface {
	ExecuteWalletRoute(context.Context, store.WalletRouteInput) (models.Transaction, error)
	RouteTransaction(context.Context, int64, string) (models.Transaction, error)
}

type routeRecipientBackend interface {
	UserByIdentifier(context.Context, string) (models.User, error)
}

type routeMarketRateProvider interface {
	ExchangeRate(context.Context, string, string) (decimal.Decimal, error)
}

type cachedRouteRate struct {
	rate      decimal.Decimal
	source    string
	expiresAt time.Time
}

func (s *Server) ConfigureRouting(homeCountry string, sandboxEnabled bool, appName, exciseRate, vatRate string) {
	s.routingHomeCountry = strings.ToUpper(strings.TrimSpace(homeCountry))
	if s.routingHomeCountry == "" {
		s.routingHomeCountry = "KE"
	}
	s.routingSandbox = sandboxEnabled
	if strings.TrimSpace(appName) != "" {
		s.routingAppName = strings.TrimSpace(appName)
	}
	if strings.TrimSpace(exciseRate) != "" {
		s.routingExciseRate = strings.TrimSpace(exciseRate)
	}
	if strings.TrimSpace(vatRate) != "" {
		s.routingVATRate = strings.TrimSpace(vatRate)
	}
}

func (s *Server) ConfigureMarketRates(settings config.ExchangeRateConfig) {
	s.routeMarketRates = routing.NewMarketRateClient(settings, nil)
}

func (s *Server) routeQuote(w http.ResponseWriter, r *http.Request) {
	var request routing.Request
	if !decodeBody(w, r, &request) {
		return
	}
	_, quote, ok := s.getRouteQuote(w, r, request)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Route quote generated", quote))
}

func (s *Server) routeExecute(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request routing.Request
	if !decodeBody(w, r, &request) {
		return
	}
	normalized, quote, ok := s.getRouteQuote(w, r, request)
	if !ok {
		return
	}
	if normalized.SourceRail != "NYLEPAY_WALLET" {
		writeJSON(w, http.StatusOK, dto.Ok("Route execution status", map[string]any{
			"status": "ROUTE_NOT_AUTOMATED", "quote": quote,
			"message": "This rail pair is quoted but not automated yet.",
		}))
		return
	}

	recipientID := int64(0)
	if normalized.SourceAsset == normalized.DestinationAsset {
		if normalized.DestinationRail != "NYLEPAY_WALLET" {
			writeJSON(w, http.StatusOK, dto.Ok("Route execution status", map[string]any{
				"status": "ROUTE_NOT_AUTOMATED", "quote": quote,
				"message": "Wallet-funded route to " + normalized.DestinationRail + " is not automated yet.",
			}))
			return
		}
		identifier := strings.TrimSpace(normalized.Destination["recipientIdentifier"])
		accountNumber := strings.TrimSpace(normalized.Destination["accountNumber"])
		if identifier != "" && accountNumber != "" {
			writeError(w, http.StatusBadRequest, "provide only one recipient identifier")
			return
		}
		if identifier == "" {
			identifier = accountNumber
		}
		if identifier == "" {
			writeError(w, http.StatusBadRequest, "destination.recipientIdentifier is required for this route")
			return
		}
		identifier, err := recipientIdentifierForTransfer(identifier, normalized.SourceAsset, normalized.Amount)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		recipients, recipientStoreOK := s.backend.(routeRecipientBackend)
		if !recipientStoreOK {
			writeError(w, http.StatusServiceUnavailable, "Wallet route recipient lookup is not configured")
			return
		}
		recipient, err := recipients.UserByIdentifier(r.Context(), identifier)
		if err != nil {
			writeFinancialError(w, err)
			return
		}
		recipientID = recipient.ID
	}

	routeBackend, configured := s.backend.(routeExecutionBackend)
	if !configured {
		writeError(w, http.StatusServiceUnavailable, "Wallet routing is not configured")
		return
	}
	input := store.WalletRouteInput{
		UserID: user.ID, RecipientUserID: recipientID,
		SourceRail: normalized.SourceRail, DestinationRail: normalized.DestinationRail,
		SourceAsset: normalized.SourceAsset, DestinationAsset: normalized.DestinationAsset,
		Amount: normalized.Amount, Rate: decimalFromMap(quote["fxRate"]),
		CustomerFee: decimalFromMap(quote["totalFee"]), Purpose: normalized.Purpose,
		IdempotencyKey: normalized.IdempotencyKey, Quote: quote,
	}
	transaction, err := routeBackend.ExecuteWalletRoute(r.Context(), input)
	if err != nil {
		if errors.Is(err, store.ErrRouteIdempotencyConflict) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeFinancialError(w, err)
		return
	}
	responseStatus, message := "COMPLETED", "NylePay wallet transfer completed."
	if normalized.SourceAsset != normalized.DestinationAsset {
		responseStatus, message = "CONVERSION_COMPLETED",
			"Funds converted inside NylePay wallet. Execute a second route to settle externally."
	}
	quote = persistedRouteQuote(transaction.Metadata, quote)
	writeJSON(w, http.StatusOK, dto.Ok("Route execution started",
		routeExecutionPayload(transaction, quote, responseStatus, message)))
}

func (s *Server) routeCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, dto.Ok(
		"Kenya-first routing capabilities",
		routing.Capabilities(s.routingHomeCountry),
	))
}

func (s *Server) routeStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	routeBackend, configured := s.backend.(routeExecutionBackend)
	if !configured {
		writeError(w, http.StatusServiceUnavailable, "Route status lookup is not configured")
		return
	}
	transaction, err := routeBackend.RouteTransaction(r.Context(), user.ID, r.PathValue("routeId"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "Route or transaction not found")
			return
		}
		log.Printf("route status lookup failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to retrieve route status")
		return
	}
	metadata, err := transactionMetadata(transaction.Metadata)
	if err != nil {
		log.Printf("route metadata could not be decoded for transaction %d: %v", transaction.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to retrieve route status")
		return
	}
	routeID := transaction.TransactionCode
	if routeID == "" {
		routeID = strconv.FormatInt(transaction.ID, 10)
	}
	route := map[string]any{
		"routeId": routeID, "transactionId": transaction.ID,
		"transactionCode": transaction.TransactionCode, "status": transaction.Status,
		"type": transaction.Type, "provider": transaction.Provider,
		"amount": transaction.Amount, "currency": transaction.Currency,
		"externalId": transaction.ExternalID, "createdAt": transaction.Timestamp.Format(time.RFC3339),
		"route":   metadataValue(metadata, "route", transaction.Provider),
		"purpose": metadataValue(metadata, "purpose", ""), "metadata": metadata,
	}
	writeJSON(w, http.StatusOK, dto.Ok("Route status retrieved", route))
}

func (s *Server) sandboxHealth(w http.ResponseWriter, _ *http.Request) {
	environment := "PRODUCTION"
	message := "Production mode. Live provider operations remain individually gated by provider configuration."
	if s.routingSandbox {
		environment = "SANDBOX"
		message = "Sandbox mode active. No live routing provider operations are enabled by this flag alone."
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "UP", "app": s.routingAppName, "sandbox": s.routingSandbox,
		"environment": environment, "timestamp": time.Now().Format(time.RFC3339),
		"message": message,
		"endpoints": map[string]string{
			"register": "POST /api/auth/register", "login": "POST /api/auth/login",
			"merchant": "POST /api/merchant/register", "paymentLink": "POST /api/merchant/payment-link",
			"swagger": "/swagger-ui.html",
		},
	})
}

func (s *Server) getRouteQuote(
	w http.ResponseWriter,
	r *http.Request,
	request routing.Request,
) (routing.Request, map[string]any, bool) {
	normalized, err := routing.NormalizeRequest(request, s.routingHomeCountry)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return routing.Request{}, nil, false
	}
	rate, rateSource, err := s.routeRate(r.Context(), normalized.SourceAsset, normalized.DestinationAsset)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Unable to retrieve an exchange rate for this route")
		return routing.Request{}, nil, false
	}
	quote, err := routing.Quote(
		normalized, rate, rateSource, s.routingExciseRate, s.routingVATRate, time.Now(),
	)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return routing.Request{}, nil, false
	}
	return normalized, quote, true
}

func (s *Server) routeRate(ctx context.Context, from, to string) (decimal.Decimal, string, error) {
	if from == to {
		return decimal.NewFromInt(1), "identity", nil
	}
	if isPeggedAsset(from) && isPeggedAsset(to) {
		return decimal.NewFromInt(1), "stablecoin_peg", nil
	}
	key := from + "_" + to
	s.routeRateMu.RLock()
	cached, ok := s.routeRateCache[key]
	s.routeRateMu.RUnlock()
	if ok && time.Now().Before(cached.expiresAt) {
		return cached.rate, cached.source, nil
	}

	if s.routeMarketRates != nil {
		rate, err := s.routeMarketRates.ExchangeRate(ctx, from, to)
		if err == nil && rate.IsPositive() {
			s.cacheRouteRate(key, rate, "live")
			return rate, "live", nil
		}
		if err != nil {
			log.Printf("market route rate lookup failed for %s/%s; trying configured fallback: %v", from, to, err)
		}
	}
	if s.cryptoTrading != nil && from != "KSH" && to != "KSH" && from != "USD" && to != "USD" {
		rate, err := s.cryptoTrading.ExchangeRate(ctx, from, to)
		if err == nil && rate.IsPositive() {
			s.cacheRouteRate(key, rate, "live")
			return rate, "live", nil
		}
		if err != nil {
			log.Printf("live route rate lookup failed for %s/%s; using configured fallback: %v", from, to, err)
		}
	}
	rate, err := routing.StaticRate(from, to)
	if err != nil {
		return decimal.Zero, "", err
	}
	s.cacheRouteRate(key, rate, "static_fallback")
	return rate, "static_fallback", nil
}

func isPeggedAsset(asset string) bool {
	switch asset {
	case "USD", "USDT", "USDC", "DAI":
		return true
	default:
		return false
	}
}

func (s *Server) cacheRouteRate(key string, rate decimal.Decimal, source string) {
	s.routeRateMu.Lock()
	if s.routeRateCache == nil {
		s.routeRateCache = make(map[string]cachedRouteRate)
	}
	s.routeRateCache[key] = cachedRouteRate{
		rate: rate, source: source, expiresAt: time.Now().Add(5 * time.Minute),
	}
	s.routeRateMu.Unlock()
}

func routeExecutionPayload(
	transaction models.Transaction,
	quote map[string]any,
	status, message string,
) map[string]any {
	return map[string]any{
		"status": status, "transactionId": transaction.ID,
		"transactionCode": transaction.TransactionCode, "provider": transaction.Provider,
		"transactionStatus": transaction.Status, "quote": quote, "message": message,
	}
}

func persistedRouteQuote(metadataJSON string, fallback map[string]any) map[string]any {
	metadata, err := transactionMetadata(metadataJSON)
	if err != nil {
		return fallback
	}
	if quote, ok := metadata["quote"].(map[string]any); ok {
		return quote
	}
	return fallback
}

func transactionMetadata(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		return nil, err
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	return metadata, nil
}

func metadataValue(metadata map[string]any, key string, fallback any) any {
	if value, ok := metadata[key]; ok {
		return value
	}
	return fallback
}

func decimalFromMap(value any) decimal.Decimal {
	switch typed := value.(type) {
	case decimal.Decimal:
		return typed
	case string:
		parsed, err := decimal.NewFromString(typed)
		if err == nil {
			return parsed
		}
	case json.Number:
		parsed, err := decimal.NewFromString(typed.String())
		if err == nil {
			return parsed
		}
	}
	return decimal.Zero
}
