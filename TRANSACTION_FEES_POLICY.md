# NylePay Transaction Fee Policy

Last updated: 2026-05-27

This document describes the first backend implementation of NylePay transaction charges for non-crypto rails. Crypto and on-chain pricing remains outside this policy for now.

## Tax Treatment

NylePay stores fees as a tax-aware breakdown:

- `baseFee`: NylePay's fee before tax.
- `exciseDuty`: Kenyan excise duty charged on the fee.
- `vat`: optional VAT component, currently defaulted to `0.00`.
- `customerFee`: `baseFee + exciseDuty + vat`.
- `totalDebit`: `amount + customerFee`.

Current implementation defaults:

- Excise duty: `15%` of the base fee.
- VAT: `0%` until a new law is passed and confirmed.

Why: the current Excise Duty Act lists money transfer service fees by banks, money transfer agencies, financial service providers, cellular phone service providers, and National Payment System Act payment service providers at `15%` of the excisable value. KRA also lists fees charged for money transfer among excisable services.

Finance Bill 2026 is under public participation. There is public discussion about VAT treatment of money transfer, payment processing, settlement, merchant acquiring, gateway, and aggregation services. Because that is not final law, the backend does not hard-code it. If it becomes law, set:

```properties
nylepay.fees.vat-rate=16.00
```

Sources to review before changing production tax settings:

- KRA, Excise Duty Act revised text: https://ikesra.kra.go.ke/bitstreams/59d04f1e-28a9-45db-9e93-3889cf58a6ee/download
- KRA, Types of Taxes: https://www.kra.go.ke/business/societies/paying-taxes/societies-types-of-taxes
- Parliament, Finance Bill 2026 page: https://parliament.go.ke/node/25767
- National Treasury, public participation framework: https://www.treasury.go.ke/call-public-participation

## Implemented Backend Flow

The central fee engine is:

`src/main/java/com/nyle/nylepay/services/routing/RouteFeePolicy.java`

It is used by:

- `RouteQuoteService` for backend quotes.
- `TransactionService.createWithdrawal` for NylePay to M-Pesa, Airtel Money, bank, Visa, GlobalPay, PayPal, and similar wallet-funded payouts.
- `TransactionService.createTransfer` for NylePay to NylePay.
- `TransactionService.createLocalPayment` for Till, Paybill, Pochi, and Send Money.
- `LocalPaymentController` balance validation, so users must have enough for `amount + fee`.

Fee metadata is saved on transactions:

- `fee`
- `baseFee`
- `exciseDuty`
- `vat`
- `feePolicy`
- `feeTaxable`
- `totalDeduction`

Fee ledger entries are still created as `FEE` transactions when the final provider callback completes.

## NylePay to NylePay

Internal transfers are free up to KES 10,000. After that, small fixed fees apply.

| Amount band | Base fee | Customer fee with 15% excise |
|---:|---:|---:|
| 0 - 10,000 | 0 | 0 |
| 10,001 - 50,000 | 5 | 5.75 |
| 50,001 - 150,000 | 10 | 11.50 |
| 150,001 - 500,000 | 20 | 23.00 |
| 500,001+ | 30 | 34.50 |

## NylePay to M-Pesa

M-Pesa payout charges are intentionally below normal M-Pesa customer bands. Amounts under KES 100 are free.

| Amount band | Base fee | Customer fee with 15% excise |
|---:|---:|---:|
| 0 - 100 | 0 | 0 |
| 101 - 500 | 5 | 5.75 |
| 501 - 1,000 | 8 | 9.20 |
| 1,001 - 2,500 | 12 | 13.80 |
| 2,501 - 5,000 | 16 | 18.40 |
| 5,001 - 10,000 | 22 | 25.30 |
| 10,001 - 20,000 | 28 | 32.20 |
| 20,001 - 35,000 | 35 | 40.25 |
| 35,001 - 50,000 | 45 | 51.75 |
| 50,001 - 150,000 | 55 | 63.25 |
| 150,001+ | 70 | 80.50 |

## NylePay to Airtel Money

Airtel Money uses slightly lower base bands than M-Pesa where possible.

| Amount band | Base fee | Customer fee with 15% excise |
|---:|---:|---:|
| 0 - 100 | 0 | 0 |
| 101 - 500 | 4 | 4.60 |
| 501 - 1,000 | 7 | 8.05 |
| 1,001 - 2,500 | 10 | 11.50 |
| 2,501 - 5,000 | 14 | 16.10 |
| 5,001 - 10,000 | 18 | 20.70 |
| 10,001 - 20,000 | 24 | 27.60 |
| 20,001 - 35,000 | 30 | 34.50 |
| 35,001 - 50,000 | 38 | 43.70 |
| 50,001 - 150,000 | 50 | 57.50 |
| 150,001+ | 65 | 74.75 |

## NylePay to Bank

Bank payouts are priced lower than legacy bank percentage fees and capped by fixed bands.

| Amount band | Base fee | Customer fee with 15% excise |
|---:|---:|---:|
| 0 - 100 | 0 | 0 |
| 101 - 5,000 | 25 | 28.75 |
| 5,001 - 20,000 | 35 | 40.25 |
| 20,001 - 50,000 | 50 | 57.50 |
| 50,001 - 150,000 | 75 | 86.25 |
| 150,001 - 500,000 | 100 | 115.00 |
| 500,001+ | 150 | 172.50 |

## Till, Paybill, and Pochi

Till payments are free to the user, matching the expected M-Pesa Buy Goods experience.

| Rail | Policy |
|---|---|
| Till | Free |
| Paybill | Small Paybill band |
| Pochi | M-Pesa mobile money band |

Paybill bands:

| Amount band | Base fee | Customer fee with 15% excise |
|---:|---:|---:|
| 0 - 100 | 0 | 0 |
| 101 - 500 | 3 | 3.45 |
| 501 - 1,000 | 5 | 5.75 |
| 1,001 - 2,500 | 8 | 9.20 |
| 2,501 - 5,000 | 12 | 13.80 |
| 5,001 - 10,000 | 16 | 18.40 |
| 10,001 - 20,000 | 22 | 25.30 |
| 20,001 - 50,000 | 30 | 34.50 |
| 50,001+ | 40 | 46.00 |

## Visa and GlobalPay

Visa and M-Pesa GlobalPay-style outbound card transfers use card payout bands.

| Amount band, KES | Base fee | Customer fee with 15% excise |
|---:|---:|---:|
| 0 - 500 | 25 | 28.75 |
| 501 - 5,000 | 45 | 51.75 |
| 5,001 - 20,000 | 80 | 92.00 |
| 20,001 - 50,000 | 150 | 172.50 |
| 50,001 - 150,000 | 250 | 287.50 |
| 150,001+ | 400 | 460.00 |

For non-KES card transfers, the backend uses `1.2%` of amount with a minimum of `0.50` and maximum of `25.00` in that currency, then applies configured tax on the fee.

## Top Ups

NylePay does not charge its own fee when the destination is the NylePay wallet:

- M-Pesa to NylePay wallet: NylePay fee `0`.
- Airtel Money to NylePay wallet: NylePay fee `0`.
- Bank to NylePay wallet: NylePay fee `0`.

Any provider-side collection fee should be treated separately when real provider APIs expose it.

## Frontend Contract For Next Step

The frontend should call `POST /api/routes/quote` as the user types an amount and display:

- `amountIn`
- `baseFee`
- `exciseDuty`
- `vat`
- `totalFee`
- `totalDebit`
- `feePolicy`

For local payment endpoints that do not yet call the route quote directly, the frontend can map the same rails:

- Send to mobile: `NYLEPAY_WALLET -> MPESA` or `NYLEPAY_WALLET -> AIRTEL_MONEY`
- Move Money to bank: `NYLEPAY_WALLET -> BANK`
- Till: `NYLEPAY_WALLET -> TILL`
- Paybill: `NYLEPAY_WALLET -> PAYBILL`
- Visa: `NYLEPAY_WALLET -> VISA`
