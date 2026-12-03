package routing

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

var supportedRails = []string{
	"NYLEPAY_WALLET", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK",
	"CARD", "VISA", "ONCHAIN", "CEX", "PAYPAL", "TILL", "PAYBILL",
	"POCHI", "MERCHANT",
}

var supportedAssets = []string{"KSH", "USD", "USDT", "USDC", "DAI", "ETH", "BTC"}

type Request struct {
	SourceRail       string            `json:"sourceRail"`
	DestinationRail  string            `json:"destinationRail"`
	SourceAsset      string            `json:"sourceAsset"`
	DestinationAsset string            `json:"destinationAsset"`
	Amount           decimal.Decimal   `json:"amount"`
	Country          string            `json:"country"`
	Purpose          string            `json:"purpose"`
	IdempotencyKey   string            `json:"idempotencyKey"`
	Destination      map[string]string `json:"destination"`
	Metadata         map[string]string `json:"metadata"`
}

func NormalizeRequest(request Request, supportedCountries ...string) (Request, error) {
	request.SourceRail = normalizeRail(request.SourceRail)
	request.DestinationRail = normalizeRail(request.DestinationRail)
	request.SourceAsset = normalizeAsset(request.SourceAsset)
	request.DestinationAsset = normalizeAsset(request.DestinationAsset)
	if request.DestinationAsset == "" {
		request.DestinationAsset = request.SourceAsset
	}
	request.Country = strings.ToUpper(strings.TrimSpace(request.Country))
	if request.Country == "" {
		request.Country = "KE"
	}
	if request.Destination == nil {
		request.Destination = map[string]string{}
	}
	if request.Metadata == nil {
		request.Metadata = map[string]string{}
	}

	if request.SourceRail == "" {
		return Request{}, errors.New("sourceRail is required")
	}
	if request.DestinationRail == "" {
		return Request{}, errors.New("destinationRail is required")
	}
	if !contains(supportedRails, request.SourceRail) {
		return Request{}, fmt.Errorf("Unsupported sourceRail: %s", request.SourceRail)
	}
	if !contains(supportedRails, request.DestinationRail) {
		return Request{}, fmt.Errorf("Unsupported destinationRail: %s", request.DestinationRail)
	}
	if !contains(supportedAssets, request.SourceAsset) {
		return Request{}, fmt.Errorf("Unsupported sourceAsset: %s", request.SourceAsset)
	}
	if !contains(supportedAssets, request.DestinationAsset) {
		return Request{}, fmt.Errorf("Unsupported destinationAsset: %s", request.DestinationAsset)
	}
	if request.Amount.LessThan(decimal.RequireFromString("0.01")) {
		return Request{}, errors.New("Amount must be at least 0.01")
	}
	if len(supportedCountries) == 0 {
		supportedCountries = []string{"KE"}
	}
	countrySupported := false
	for _, country := range supportedCountries {
		if request.Country == strings.ToUpper(strings.TrimSpace(country)) {
			countrySupported = true
			break
		}
	}
	if !countrySupported {
		return Request{}, fmt.Errorf("Unsupported country: %s. Supported: %s",
			request.Country, strings.Join(supportedCountries, ", "))
	}
	if len(request.IdempotencyKey) > 128 {
		return Request{}, errors.New("idempotencyKey must not exceed 128 characters")
	}
	return request, nil
}

func Quote(
	request Request,
	rate decimal.Decimal,
	rateSource string,
	exciseRate, vatRate string,
	now time.Time,
) (map[string]any, error) {
	if !rate.IsPositive() {
		return nil, errors.New("exchange rate must be greater than zero")
	}
	destinationAmount := money(request.Amount.Mul(rate))
	fee, err := quoteFee(
		request.SourceRail,
		request.DestinationRail,
		destinationAmount,
		request.DestinationAsset,
		exciseRate,
		vatRate,
	)
	if err != nil {
		return nil, err
	}
	percentFee, err := quoteFee(
		request.SourceRail,
		request.DestinationRail,
		decimal.NewFromInt(10000),
		"KSH",
		exciseRate,
		vatRate,
	)
	if err != nil {
		return nil, err
	}
	percent := decimal.Zero
	if !percentFee.amount.IsZero() {
		percent = percentFee.baseFee.Mul(decimal.NewFromInt(100)).DivRound(decimal.NewFromInt(10000), 2)
	}
	providerCostEstimate := estimateNetworkFee(
		request.SourceRail,
		request.DestinationRail,
		request.DestinationAsset,
	)
	networkFee := money(decimal.Zero)
	netAmount := destinationAmount
	if netAmount.IsNegative() {
		netAmount = decimal.Zero
	}
	if rateSource == "" {
		rateSource = "static_fallback"
	}
	if now.IsZero() {
		now = time.Now()
	}

	return map[string]any{
		"route":                request.SourceRail + "_TO_" + request.DestinationRail,
		"country":              request.Country,
		"sourceRail":           request.SourceRail,
		"destinationRail":      request.DestinationRail,
		"sourceAsset":          request.SourceAsset,
		"destinationAsset":     request.DestinationAsset,
		"amountIn":             request.Amount,
		"fxRate":               rate,
		"grossAmountOut":       destinationAmount,
		"nylePayFee":           fee.customerFee,
		"baseFee":              fee.baseFee,
		"exciseDuty":           fee.exciseDuty,
		"vat":                  fee.vat,
		"totalFee":             fee.customerFee,
		"totalDebit":           fee.totalDebit,
		"feePolicy":            fee.policy,
		"feeBreakdown":         fee.asMap(request.SourceRail, request.DestinationRail, request.DestinationAsset, destinationAmount),
		"feePercent":           percent,
		"networkFeeEstimate":   networkFee,
		"providerCostEstimate": providerCostEstimate,
		"netAmountOut":         netAmount,
		"estimatedSpeed":       estimateSpeed(request.SourceRail, request.DestinationRail),
		"settlementMode":       settlementMode(request.SourceRail, request.DestinationRail),
		"legs":                 buildLegs(request),
		"quoteExpiresAt":       now.Add(5 * time.Minute).Format(time.RFC3339),
		"rateSource":           rateSource,
		"message":              "Quote valid for 5 minutes. FX rate is indicative and locked only when execution starts.",
	}, nil
}

func Capabilities(country string) map[string]any {
	country = strings.ToUpper(strings.TrimSpace(country))
	if country == "" {
		country = "KE"
	}
	return map[string]any{
		"country":             country,
		"sourceRails":         []string{"NYLEPAY_WALLET", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK", "CARD", "PAYPAL", "ONCHAIN", "CEX"},
		"destinationRails":    []string{"NYLEPAY_WALLET", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK", "VISA", "PAYPAL", "TILL", "PAYBILL", "POCHI", "ONCHAIN", "MERCHANT"},
		"assets":              append([]string(nil), supportedAssets...),
		"exampleRoutes":       []string{"MPESA_TO_PESALINK", "AIRTEL_MONEY_TO_NYLEPAY_WALLET", "NYLEPAY_WALLET_TO_AIRTEL_MONEY", "USDT_TO_AIRTEL_MONEY", "PAYPAL_TO_NYLEPAY_WALLET"},
		"accountNumberFormat": "NPYXXXXXXXX",
		"automatedRoutes":     []string{"NYLEPAY_WALLET_TO_NYLEPAY_WALLET"},
		"message":             "NylePay routes money by intent: where it is, where it should go, and the rail policy in between.",
	}
}

func StaticRate(from, to string) (decimal.Decimal, error) {
	from, to = normalizeAsset(from), normalizeAsset(to)
	if !contains(supportedAssets, from) || !contains(supportedAssets, to) {
		return decimal.Zero, fmt.Errorf("no configured exchange rate for %s/%s", from, to)
	}
	if from == to {
		return decimal.NewFromInt(1), nil
	}
	if rate, ok := explicitRates[from+"_"+to]; ok {
		return rate, nil
	}
	fromUSD, fromOK := usdRates[from]
	toUSD, toOK := usdRates[to]
	if !fromOK || !toOK || !toUSD.IsPositive() {
		return decimal.Zero, fmt.Errorf("no configured exchange rate for %s/%s", from, to)
	}
	return fromUSD.DivRound(toUSD, 18), nil
}

var explicitRates = map[string]decimal.Decimal{
	"KSH_USD":  decimal.RequireFromString("0.0077"),
	"USD_KSH":  decimal.RequireFromString("129.5"),
	"KSH_USDT": decimal.RequireFromString("0.0077"),
	"KSH_USDC": decimal.RequireFromString("0.0077"),
	"KSH_DAI":  decimal.RequireFromString("0.0077"),
	"USDT_KSH": decimal.RequireFromString("129.5"),
	"USDC_KSH": decimal.RequireFromString("129.5"),
	"DAI_KSH":  decimal.RequireFromString("129.5"),
	"ETH_KSH":  decimal.NewFromInt(450000),
	"BTC_KSH":  decimal.NewFromInt(13000000),
	"USD_ETH":  decimal.RequireFromString("0.0003"),
	"USD_BTC":  decimal.RequireFromString("0.000022"),
	"ETH_BTC":  decimal.RequireFromString("0.067"),
	"BTC_ETH":  decimal.NewFromInt(15),
}

var usdRates = map[string]decimal.Decimal{
	"KSH":  decimal.RequireFromString("0.0077"),
	"USD":  decimal.NewFromInt(1),
	"USDT": decimal.NewFromInt(1),
	"USDC": decimal.NewFromInt(1),
	"DAI":  decimal.NewFromInt(1),
	"ETH":  decimal.NewFromInt(3000),
	"BTC":  decimal.NewFromInt(45000),
}

type feeBreakdown struct {
	amount      decimal.Decimal
	baseFee     decimal.Decimal
	exciseDuty  decimal.Decimal
	vat         decimal.Decimal
	customerFee decimal.Decimal
	totalDebit  decimal.Decimal
	policy      string
	taxable     bool
}

func (fee feeBreakdown) asMap(source, destination, currency string, amount decimal.Decimal) map[string]any {
	return map[string]any{
		"sourceRail": source, "destinationRail": destination, "currency": currency,
		"amount": amount, "baseFee": fee.baseFee, "exciseDuty": fee.exciseDuty,
		"vat": fee.vat, "customerFee": fee.customerFee, "totalDebit": fee.totalDebit,
		"policy": fee.policy, "taxable": fee.taxable,
	}
}

func quoteFee(source, destination string, amount decimal.Decimal, currency, exciseRate, vatRate string) (feeBreakdown, error) {
	amount = money(amount)
	excise, err := parsePercent(exciseRate, "15")
	if err != nil {
		return feeBreakdown{}, err
	}
	vat, err := parsePercent(vatRate, "0")
	if err != nil {
		return feeBreakdown{}, err
	}
	baseFee, taxable, policy := baseFee(source, destination, amount, normalizeAsset(currency))
	exciseDuty, vatAmount := money(decimal.Zero), money(decimal.Zero)
	if taxable {
		exciseDuty = percentOf(baseFee, excise)
		vatAmount = percentOf(baseFee, vat)
	}
	customerFee := money(baseFee.Add(exciseDuty).Add(vatAmount))
	return feeBreakdown{
		amount: amount, baseFee: baseFee, exciseDuty: exciseDuty, vat: vatAmount,
		customerFee: customerFee, totalDebit: money(amount.Add(customerFee)),
		policy: policy, taxable: taxable,
	}, nil
}

func baseFee(source, destination string, amount decimal.Decimal, currency string) (decimal.Decimal, bool, string) {
	if touchesCrypto(source, destination) {
		return percentOf(amount, decimal.NewFromFloat(1.5)), false, "legacy_crypto_fee"
	}
	if destination == "NYLEPAY_WALLET" && source != "NYLEPAY_WALLET" {
		return money(decimal.Zero), true, "inbound_top_up_free"
	}
	if source == "NYLEPAY_WALLET" && destination == "NYLEPAY_WALLET" {
		return band(amount, []feeBand{{"10000", "0"}, {"50000", "5"}, {"150000", "10"}, {"500000", "20"}, {"", "30"}}), true, "nylepay_to_nylepay_internal"
	}
	if destination == "TILL" || destination == "MERCHANT_TILL" {
		return money(decimal.Zero), true, "till_payment_free"
	}
	if destination == "MPESA" || destination == "SEND_MONEY" || destination == "POCHI" {
		return mobileMoneyBand(amount, false), true, "nylepay_to_mpesa_band"
	}
	if destination == "AIRTEL_MONEY" {
		return mobileMoneyBand(amount, true), true, "nylepay_to_airtel_money_band"
	}
	if destination == "PAYBILL" {
		return band(amount, []feeBand{{"100", "0"}, {"500", "3"}, {"1000", "5"}, {"2500", "8"}, {"5000", "12"}, {"10000", "16"}, {"20000", "22"}, {"50000", "30"}, {"", "40"}}), true, "paybill_band"
	}
	if destination == "BANK" || destination == "PESALINK" {
		return band(amount, []feeBand{{"100", "0"}, {"5000", "25"}, {"20000", "35"}, {"50000", "50"}, {"150000", "75"}, {"500000", "100"}, {"", "150"}}), true, "nylepay_to_bank_band"
	}
	if destination == "VISA" || destination == "CARD" {
		if currency != "KSH" {
			fee := amount.Mul(decimal.RequireFromString("0.012"))
			if fee.LessThan(decimal.RequireFromString("0.50")) {
				fee = decimal.RequireFromString("0.50")
			}
			if fee.GreaterThan(decimal.NewFromInt(25)) {
				fee = decimal.NewFromInt(25)
			}
			return fee, true, "card_band"
		}
		return band(amount, []feeBand{{"500", "25"}, {"5000", "45"}, {"20000", "80"}, {"50000", "150"}, {"150000", "250"}, {"", "400"}}), true, "card_band"
	}
	if destination == "MERCHANT" {
		return percentOf(amount, decimal.RequireFromString("1.5")), true, "merchant_percent"
	}
	if source == "PAYPAL" || destination == "PAYPAL" {
		return percentOf(amount, decimal.RequireFromString("2.5")), true, "paypal_percent"
	}
	return percentOf(amount, decimal.NewFromInt(1)), true, "default_local_percent"
}

type feeBand struct {
	upper string
	fee   string
}

func band(amount decimal.Decimal, bands []feeBand) decimal.Decimal {
	for _, item := range bands {
		if item.upper == "" || amount.LessThanOrEqual(decimal.RequireFromString(item.upper)) {
			return decimal.RequireFromString(item.fee)
		}
	}
	return money(decimal.Zero)
}

func mobileMoneyBand(amount decimal.Decimal, airtel bool) decimal.Decimal {
	fees := []string{"5", "8", "12", "16", "22", "28", "35", "45", "55", "70"}
	if airtel {
		fees = []string{"4", "7", "10", "14", "18", "24", "30", "38", "50", "65"}
	}
	bands := []feeBand{{"100", "0"}}
	upperLimits := []string{"500", "1000", "2500", "5000", "10000", "20000", "35000", "50000", "150000", ""}
	for i, upper := range upperLimits {
		bands = append(bands, feeBand{upper, fees[i]})
	}
	return band(amount, bands)
}

func percentOf(amount, percent decimal.Decimal) decimal.Decimal {
	return money(amount.Mul(percent).DivRound(decimal.NewFromInt(100), 6))
}

func money(amount decimal.Decimal) decimal.Decimal {
	return amount.Round(2)
}

func parsePercent(value, fallback string) (decimal.Decimal, error) {
	if strings.TrimSpace(value) == "" {
		value = fallback
	}
	rate, err := decimal.NewFromString(value)
	if err != nil || rate.IsNegative() || rate.GreaterThan(decimal.NewFromInt(100)) {
		return decimal.Zero, fmt.Errorf("invalid fee percentage %q", value)
	}
	return rate, nil
}

func estimateNetworkFee(source, destination, asset string) decimal.Decimal {
	switch destination {
	case "MPESA", "AIRTEL_MONEY", "TILL", "PAYBILL", "POCHI":
		return decimal.NewFromInt(5)
	case "PESALINK":
		return decimal.NewFromInt(25)
	case "BANK":
		return decimal.NewFromInt(30)
	}
	if source == "CARD" || destination == "CARD" || source == "PAYPAL" || destination == "PAYPAL" {
		return decimal.NewFromInt(45)
	}
	if source == "ONCHAIN" || destination == "ONCHAIN" {
		if asset == "KSH" || asset == "KES" {
			return decimal.NewFromInt(150)
		}
		return decimal.NewFromInt(1)
	}
	return money(decimal.Zero)
}

func estimateSpeed(source, destination string) string {
	switch {
	case source == "NYLEPAY_WALLET" && destination == "NYLEPAY_WALLET":
		return "instant"
	case source == "ONCHAIN" || destination == "ONCHAIN":
		return "5-30 minutes after confirmations"
	case source == "PAYPAL":
		return "after PayPal checkout capture and risk review"
	case destination == "PAYPAL":
		return "provider-dependent after PayPal payout submission"
	case destination == "PESALINK":
		return "near real-time bank switch settlement"
	case source == "AIRTEL_MONEY" || destination == "AIRTEL_MONEY":
		return "near real-time after Airtel Money callback"
	case destination == "BANK":
		return "minutes to T+1 depending on bank/provider"
	default:
		return "near real-time after provider callback"
	}
}

func settlementMode(source, destination string) string {
	if source == "NYLEPAY_WALLET" {
		return "wallet-funded"
	}
	switch source {
	case "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK", "CARD", "ONCHAIN", "PAYPAL":
		return "inbound-confirmation-required"
	case "CEX":
		return "liquidity-provider-required"
	default:
		return "provider-confirmation-required"
	}
}

func buildLegs(request Request) []map[string]any {
	legs := []map[string]any{{
		"step": 1, "rail": request.SourceRail, "action": "collect", "asset": request.SourceAsset,
	}}
	if request.SourceAsset != request.DestinationAsset {
		legs = append(legs, map[string]any{
			"step": len(legs) + 1, "rail": "NYLEPAY_ROUTER", "action": "convert",
			"from": request.SourceAsset, "to": request.DestinationAsset,
		})
	}
	legs = append(legs, map[string]any{
		"step": len(legs) + 1, "rail": request.DestinationRail,
		"action": "settle", "asset": request.DestinationAsset,
	})
	return legs
}

func normalizeRail(value string) string {
	switch normalized := strings.ToUpper(strings.TrimSpace(value)); normalized {
	case "WALLET":
		return "NYLEPAY_WALLET"
	case "AIRTEL", "AIRTELMONEY":
		return "AIRTEL_MONEY"
	case "PESA_LINK", "IPSL":
		return "PESALINK"
	default:
		return normalized
	}
}

func normalizeAsset(value string) string {
	normalized := strings.ToUpper(strings.TrimSpace(value))
	if normalized == "KES" {
		return "KSH"
	}
	return normalized
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func touchesCrypto(source, destination string) bool {
	return source == "ONCHAIN" || destination == "ONCHAIN" ||
		source == "CEX" || destination == "CEX" ||
		source == "CRYPTO" || destination == "CRYPTO"
}
