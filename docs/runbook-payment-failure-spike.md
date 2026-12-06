# Runbook: payment failure spike

## Symptom

The share of `FAILED` transactions over the last hour is well above the usual 8 to 9 percent.

## First question: who is failing?

Group recent failures by `failure_codes.category`.

- **USER** dominated (Z9 insufficient funds, ZM wrong PIN): usually not an incident. Check whether a large merchant launched a campaign that brought in many low-balance users.
- **BANK** or **NETWORK** dominated (U30, U67, U28, BT): likely a remitter bank or PSP degradation. Break down by payer bank if available, and check whether failures cluster in time.
- **RISK** dominated (U16, U90): a risk rule may have changed. Check which merchants are affected.
- **MERCHANT** dominated (YG): the payee PSP is rejecting credits; narrow to the affected merchants.

## Second question: is it one merchant?

Compute failure rate per merchant over the window and compare with the previous week. A single merchant with a much higher rate than its own baseline points to a merchant-side integration problem, not the platform.

## What not to do

Do not retry non-retryable failures (`failure_codes.retryable = false`). Retrying Z9 or ZM only adds load and annoys users.
