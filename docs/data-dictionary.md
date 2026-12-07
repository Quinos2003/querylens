# Payments data dictionary

## Money

All amounts are stored in **paise** as `bigint` (1 rupee = 100 paise). Divide by 100 to show rupees. Never sum amounts across `status` values unless that is the intent: only `SUCCESS` transactions moved money.

## Transactions

`transactions` has one row per payment attempt.

- `txn_type = 'P2P'`: person to person. `payee_user_id` is set, `merchant_id` is NULL.
- `txn_type = 'P2M'`: person to merchant. `merchant_id` is set, `payee_user_id` is NULL.
- `status` is `SUCCESS`, `FAILED` or `PENDING`. `failure_code` is set only for `FAILED`.
- `completed_at` is NULL while a payment is `PENDING`.

**Failure rate** for a merchant is `count(*) FILTER (WHERE status = 'FAILED') / count(*)` over its P2M transactions in the period. Exclude `PENDING` from the denominator when you want the rate over settled payments only.

**GMV** (gross merchandise value) is the sum of `amount_paise` for `SUCCESS` P2M transactions. Net GMV subtracts successful refunds.

## Failure codes

`failure_codes.category` says who caused the failure:

| Category | Meaning | Typical codes |
|---|---|---|
| USER | Payer side: balance, PIN, limits, declined | Z9, ZM, Z8, Z7, ZA |
| BANK | Remitter or beneficiary bank problem | U30, U67, XB, YE |
| NETWORK | PSP or switch unreachable, timeouts | U28, BT, RB |
| RISK | Blocked by a risk engine | U16, U90 |
| MERCHANT | Payee side rejected the credit, or mandate rule broken | YG, UM1, UM2 |

`retryable = true` means the same payment can succeed if retried later. Technical declines (BANK and NETWORK) are usually retryable; business declines (USER) are not.

## Refunds

`refunds.transaction_id` points at the original P2M payment. A refund can be partial. Only `status = 'SUCCESS'` refunds returned money.

## Mandates (UPI AutoPay)

`mandates` holds the authorisation; `mandate_executions` holds every debit attempt under it.

- A debit cycle can have up to 4 attempts (`attempt` 1 to 4). It stops at the first `SUCCESS`, after a non-retryable failure (`failure_codes.retryable = false`, e.g. Z9, UM1, UM3, UM4), or after 4 attempts that all failed with retryable codes. A failed cycle can therefore end on a retryable code; to find cycles that failed for good, check that no attempt succeeded, not the last failure code.
- All attempts in one cycle share `notified_at`, so a cycle is `(mandate_id, notified_at)`.
- **First-attempt success rate** uses only `attempt = 1`.
- **Eventual success rate** for a cycle counts a cycle as successful if any attempt succeeded.
- Every debit must be preceded by a pre-debit notification at least 24 hours earlier (`notified_at`). Failure code `UM2` means this rule was broken: those rows have `executed_at - notified_at` under 24 hours, and the cycle is not retried.
