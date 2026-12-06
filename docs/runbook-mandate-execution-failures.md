# Runbook: mandate execution failures

## Context

UPI AutoPay debits run under a mandate. Each debit cycle gets up to 4 attempts. A notification must reach the user at least 24 hours before the debit.

## Triage

1. Compare **first-attempt** success with **eventual** success. A drop in first-attempt success with stable eventual success means retries are absorbing a transient problem (often U30 or U67 at the bank).
2. Look for `UM2` failures. These mean the debit ran less than 24 hours after `notified_at` and is a compliance problem, not a user problem. Escalate even at low volume.
3. `UM1` means the merchant tried to debit more than `mandates.max_amount_paise`. This is a merchant integration bug.
4. `UM3` and `UM4` mean the user paused or revoked the mandate. Merchants should stop presenting debits for these; repeated attempts indicate the merchant is not consuming status updates.

## Useful slices

- Failures by merchant for mandates with `frequency = 'MONTHLY'`, the bulk of volume.
- Cycles that exhausted all 4 attempts: these are the users who will churn from the subscription.
