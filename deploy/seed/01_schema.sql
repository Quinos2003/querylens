-- Synthetic UPI payments dataset. Amounts are bigint paise to avoid floating-point money.

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE users (
    id          bigint PRIMARY KEY,
    vpa         text        NOT NULL UNIQUE,
    full_name   text        NOT NULL,
    kyc_tier    text        NOT NULL CHECK (kyc_tier IN ('MIN', 'FULL')),
    city        text        NOT NULL,
    signed_up_at timestamptz NOT NULL
);
COMMENT ON TABLE users IS 'App users who send UPI payments. One row per user account.';
COMMENT ON COLUMN users.id IS 'User identifier';
COMMENT ON COLUMN users.vpa IS 'UPI virtual payment address of the user, e.g. name@fam';
COMMENT ON COLUMN users.full_name IS 'Display name of the user';
COMMENT ON COLUMN users.kyc_tier IS 'KYC level: MIN (minimum KYC, lower limits) or FULL (full KYC)';
COMMENT ON COLUMN users.city IS 'City the user signed up from';
COMMENT ON COLUMN users.signed_up_at IS 'When the account was created';

CREATE TABLE merchants (
    id          bigint PRIMARY KEY,
    name        text NOT NULL,
    vpa         text NOT NULL UNIQUE,
    mcc         text NOT NULL,
    category    text NOT NULL,
    city        text NOT NULL,
    onboarded_at timestamptz NOT NULL
);
COMMENT ON TABLE merchants IS 'Merchants that accept UPI payments (P2M). One row per merchant.';
COMMENT ON COLUMN merchants.id IS 'Merchant identifier';
COMMENT ON COLUMN merchants.name IS 'Merchant business name';
COMMENT ON COLUMN merchants.vpa IS 'UPI virtual payment address of the merchant';
COMMENT ON COLUMN merchants.mcc IS 'Merchant category code (ISO 18245), e.g. 5411 for grocery stores';
COMMENT ON COLUMN merchants.category IS 'Human-readable merchant category derived from the MCC';
COMMENT ON COLUMN merchants.city IS 'City where the merchant operates';
COMMENT ON COLUMN merchants.onboarded_at IS 'When the merchant was onboarded';

CREATE TABLE failure_codes (
    code        text PRIMARY KEY,
    description text NOT NULL,
    category    text NOT NULL CHECK (category IN ('USER', 'BANK', 'NETWORK', 'MERCHANT', 'RISK')),
    retryable   boolean NOT NULL
);
COMMENT ON TABLE failure_codes IS 'NPCI-style UPI response codes explaining why a payment failed.';
COMMENT ON COLUMN failure_codes.code IS 'Response code returned by the UPI network, e.g. U30 or Z9';
COMMENT ON COLUMN failure_codes.description IS 'What the failure code means';
COMMENT ON COLUMN failure_codes.category IS 'Who caused the failure: USER, BANK, NETWORK, MERCHANT or RISK';
COMMENT ON COLUMN failure_codes.retryable IS 'Whether retrying the same payment can succeed';

CREATE TABLE transactions (
    id            uuid PRIMARY KEY,
    payer_id      bigint      NOT NULL REFERENCES users(id),
    payee_user_id bigint      REFERENCES users(id),
    merchant_id   bigint      REFERENCES merchants(id),
    txn_type      text        NOT NULL CHECK (txn_type IN ('P2P', 'P2M')),
    amount_paise  bigint      NOT NULL CHECK (amount_paise > 0),
    status        text        NOT NULL CHECK (status IN ('SUCCESS', 'FAILED', 'PENDING')),
    failure_code  text        REFERENCES failure_codes(code),
    rrn           text        NOT NULL UNIQUE,
    created_at    timestamptz NOT NULL,
    completed_at  timestamptz,
    CHECK ((txn_type = 'P2P') = (payee_user_id IS NOT NULL)),
    CHECK ((txn_type = 'P2M') = (merchant_id IS NOT NULL)),
    CHECK ((status = 'FAILED') = (failure_code IS NOT NULL))
);
COMMENT ON TABLE transactions IS 'UPI payment transactions, one row per payment attempt. P2P pays another user, P2M pays a merchant.';
COMMENT ON COLUMN transactions.id IS 'Transaction identifier';
COMMENT ON COLUMN transactions.payer_id IS 'User who sent the money';
COMMENT ON COLUMN transactions.payee_user_id IS 'Receiving user for P2P transfers; NULL for merchant payments';
COMMENT ON COLUMN transactions.merchant_id IS 'Receiving merchant for P2M payments; NULL for P2P transfers';
COMMENT ON COLUMN transactions.txn_type IS 'P2P (person to person) or P2M (person to merchant)';
COMMENT ON COLUMN transactions.amount_paise IS 'Payment amount in paise (1 rupee = 100 paise)';
COMMENT ON COLUMN transactions.status IS 'Outcome: SUCCESS, FAILED or PENDING';
COMMENT ON COLUMN transactions.failure_code IS 'UPI response code when status is FAILED, references failure_codes';
COMMENT ON COLUMN transactions.rrn IS 'Retrieval reference number assigned by the UPI network';
COMMENT ON COLUMN transactions.created_at IS 'When the payment was initiated';
COMMENT ON COLUMN transactions.completed_at IS 'When the payment reached a final state; NULL while PENDING';
CREATE INDEX ON transactions (created_at);
CREATE INDEX ON transactions (merchant_id, created_at);
CREATE INDEX ON transactions (payer_id, created_at);
CREATE INDEX ON transactions (status);

CREATE TABLE refunds (
    id             uuid PRIMARY KEY,
    transaction_id uuid        NOT NULL REFERENCES transactions(id),
    amount_paise   bigint      NOT NULL CHECK (amount_paise > 0),
    reason         text        NOT NULL,
    status         text        NOT NULL CHECK (status IN ('INITIATED', 'SUCCESS', 'FAILED')),
    created_at     timestamptz NOT NULL
);
COMMENT ON TABLE refunds IS 'Refunds issued against successful merchant payments, full or partial.';
COMMENT ON COLUMN refunds.id IS 'Refund identifier';
COMMENT ON COLUMN refunds.transaction_id IS 'Original payment being refunded';
COMMENT ON COLUMN refunds.amount_paise IS 'Refunded amount in paise, at most the original amount';
COMMENT ON COLUMN refunds.reason IS 'Why the refund was issued';
COMMENT ON COLUMN refunds.status IS 'Refund state: INITIATED, SUCCESS or FAILED';
COMMENT ON COLUMN refunds.created_at IS 'When the refund was requested';

CREATE TABLE mandates (
    id               uuid PRIMARY KEY,
    user_id          bigint      NOT NULL REFERENCES users(id),
    merchant_id      bigint      NOT NULL REFERENCES merchants(id),
    umn              text        NOT NULL UNIQUE,
    frequency        text        NOT NULL CHECK (frequency IN ('DAILY', 'WEEKLY', 'MONTHLY', 'QUARTERLY', 'YEARLY', 'AS_PRESENTED')),
    max_amount_paise bigint      NOT NULL CHECK (max_amount_paise > 0),
    status           text        NOT NULL CHECK (status IN ('ACTIVE', 'PAUSED', 'REVOKED', 'EXPIRED')),
    start_date       date        NOT NULL,
    end_date         date        NOT NULL,
    created_at       timestamptz NOT NULL
);
COMMENT ON TABLE mandates IS 'UPI AutoPay mandates: a user authorises a merchant to debit recurring payments up to a limit.';
COMMENT ON COLUMN mandates.id IS 'Mandate identifier';
COMMENT ON COLUMN mandates.user_id IS 'User who created the mandate';
COMMENT ON COLUMN mandates.merchant_id IS 'Merchant allowed to debit under the mandate';
COMMENT ON COLUMN mandates.umn IS 'Unique mandate number assigned by NPCI';
COMMENT ON COLUMN mandates.frequency IS 'How often the merchant may debit';
COMMENT ON COLUMN mandates.max_amount_paise IS 'Maximum amount per debit, in paise';
COMMENT ON COLUMN mandates.status IS 'ACTIVE, PAUSED by the user, REVOKED, or EXPIRED after end_date';
COMMENT ON COLUMN mandates.start_date IS 'First date a debit is allowed';
COMMENT ON COLUMN mandates.end_date IS 'Last date a debit is allowed';
COMMENT ON COLUMN mandates.created_at IS 'When the mandate was registered';

CREATE TABLE mandate_executions (
    id            uuid PRIMARY KEY,
    mandate_id    uuid        NOT NULL REFERENCES mandates(id),
    attempt       int         NOT NULL CHECK (attempt BETWEEN 1 AND 4),
    amount_paise  bigint      NOT NULL CHECK (amount_paise > 0),
    status        text        NOT NULL CHECK (status IN ('SUCCESS', 'FAILED')),
    failure_code  text        REFERENCES failure_codes(code),
    notified_at   timestamptz NOT NULL,
    executed_at   timestamptz NOT NULL,
    CHECK ((status = 'FAILED') = (failure_code IS NOT NULL))
);
COMMENT ON TABLE mandate_executions IS 'Debit attempts made under a mandate, including retries. Each debit needs a pre-debit notification at least 24 hours earlier.';
COMMENT ON COLUMN mandate_executions.id IS 'Execution attempt identifier';
COMMENT ON COLUMN mandate_executions.mandate_id IS 'Mandate the debit was made under';
COMMENT ON COLUMN mandate_executions.attempt IS 'Attempt number for this debit, 1 is the first try, up to 4 including retries';
COMMENT ON COLUMN mandate_executions.amount_paise IS 'Debit amount in paise';
COMMENT ON COLUMN mandate_executions.status IS 'SUCCESS or FAILED';
COMMENT ON COLUMN mandate_executions.failure_code IS 'UPI response code when the attempt failed';
COMMENT ON COLUMN mandate_executions.notified_at IS 'When the pre-debit notification was sent to the user';
COMMENT ON COLUMN mandate_executions.executed_at IS 'When the debit was attempted';
CREATE INDEX ON mandate_executions (mandate_id, executed_at);
