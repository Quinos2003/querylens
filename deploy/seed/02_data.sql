-- Deterministic synthetic data. Timestamps are relative to seeding time so "last week" questions work.

SELECT setseed(0.42);

INSERT INTO failure_codes (code, description, category, retryable) VALUES
('U30', 'Debit to the payer account failed at the remitter bank', 'BANK', true),
('Z9',  'Insufficient funds in the payer account', 'USER', false),
('ZM',  'Invalid UPI PIN entered', 'USER', false),
('Z6',  'Number of UPI PIN tries exceeded', 'USER', false),
('Z8',  'Per-transaction amount limit exceeded for the payer', 'USER', false),
('Z7',  'Daily transaction frequency limit exceeded', 'USER', false),
('ZA',  'Transaction declined by the payer', 'USER', false),
('U16', 'Risk threshold exceeded, transaction blocked by the bank', 'RISK', false),
('U14', 'Encryption error at the payer PSP', 'NETWORK', true),
('U17', 'PSP is not available', 'NETWORK', true),
('U28', 'Bank or PSP not reachable within timeout', 'NETWORK', true),
('U67', 'Debit timed out at the remitter bank', 'BANK', true),
('U68', 'Credit timed out at the beneficiary bank', 'BANK', true),
('U69', 'Collect request expired before the payer approved it', 'USER', false),
('U90', 'Remitter bank deemed the transaction high risk', 'RISK', false),
('U91', 'Beneficiary bank deemed the transaction high risk', 'RISK', false),
('XB',  'Invalid transaction or account frozen at the remitter bank', 'BANK', false),
('XH',  'Payer account does not exist', 'USER', false),
('XJ',  'Requested function not supported by the remitter bank', 'BANK', false),
('XN',  'No card record at the remitter bank', 'BANK', false),
('XP',  'Transaction not permitted for this account type', 'BANK', false),
('XQ',  'Transaction not permitted for the card holder', 'BANK', false),
('XY',  'Remitter bank core banking system unavailable', 'BANK', true),
('YA',  'Lost or stolen card reported', 'RISK', false),
('YC',  'Do not honour', 'BANK', false),
('YE',  'Remitting account is blocked or frozen', 'BANK', false),
('YF',  'Beneficiary account is blocked or frozen', 'MERCHANT', false),
('YG',  'Merchant error, payee PSP rejected the credit', 'MERCHANT', true),
('B1',  'Registered mobile number changed at the bank', 'USER', false),
('B3',  'Transaction not permitted to the account, e.g. minor account', 'BANK', false),
('BT',  'ACS failure, bank authentication server unavailable', 'NETWORK', true),
('RB',  'Credit reversal timed out', 'NETWORK', true),
('RP',  'Partial debit reversal', 'BANK', false),
('S95', 'Transaction amount mismatch with the collect request', 'MERCHANT', false),
('U19', 'Mandate not found or not active', 'MERCHANT', false),
('UM1', 'Mandate amount exceeds the authorised limit', 'MERCHANT', false),
('UM2', 'Pre-debit notification not sent 24 hours before execution', 'MERCHANT', false),
('UM3', 'Mandate paused by the payer', 'USER', false),
('UM4', 'Mandate revoked by the payer', 'USER', false),
('ZH',  'Invalid virtual payment address', 'USER', false);

INSERT INTO users (id, vpa, full_name, kyc_tier, city, signed_up_at)
SELECT g,
       'user' || g || '@fam',
       (ARRAY['Aarav','Diya','Vihaan','Ananya','Arjun','Isha','Kabir','Meera','Rohan','Saanvi','Aditya','Kavya'])[1 + floor(random() * 12)::int]
         || ' ' ||
       (ARRAY['Sharma','Iyer','Reddy','Gupta','Nair','Patel','Singh','Das','Khan','Mehta','Rao','Joshi'])[1 + floor(random() * 12)::int],
       CASE WHEN random() < 0.3 THEN 'MIN' ELSE 'FULL' END,
       (ARRAY['Bengaluru','Mumbai','Delhi','Hyderabad','Chennai','Pune','Kolkata','Jaipur','Lucknow','Ahmedabad'])[1 + floor(random() * 10)::int],
       now() - random() * interval '730 days'
FROM generate_series(1, 5000) g;

INSERT INTO merchants (id, name, vpa, mcc, category, city, onboarded_at)
SELECT g,
       m.prefix || ' ' || (ARRAY['Mart','Hub','Express','Store','Point','Corner','Plus','Co'])[1 + floor(random() * 8)::int] || ' ' || g,
       'merchant' || g || '@upi',
       m.mcc,
       m.category,
       (ARRAY['Bengaluru','Mumbai','Delhi','Hyderabad','Chennai','Pune','Kolkata','Jaipur','Lucknow','Ahmedabad'])[1 + floor(random() * 10)::int],
       now() - random() * interval '1000 days'
FROM generate_series(1, 300) g
CROSS JOIN LATERAL (
    SELECT * FROM (VALUES
        (0, '5411', 'Grocery', 'Fresh'),
        (1, '5812', 'Restaurants', 'Spice'),
        (2, '5814', 'Fast food', 'Quick Bite'),
        (3, '4121', 'Cabs', 'Ride'),
        (4, '5541', 'Fuel', 'Fuel'),
        (5, '5732', 'Electronics', 'Gadget'),
        (6, '5651', 'Clothing', 'Style'),
        (7, '4899', 'Subscriptions', 'Stream'),
        (8, '4900', 'Utilities', 'Power'),
        (9, '5912', 'Pharmacy', 'Care'),
        (10, '7832', 'Movies', 'Cine'),
        (11, '8299', 'Education', 'Learn')
    ) AS v(k, mcc, category, prefix)
    WHERE v.k = g % 12
) m;

-- Merchants with id divisible by 17 have a much higher failure rate, so failure-rate questions have a clear answer.
WITH base AS (
    SELECT g,
           random() < 0.7                                AS p2m,
           1 + floor(random() * 5000)::bigint            AS payer,
           1 + floor(random() * 5000)::bigint            AS payee,
           1 + floor(random() * 300)::bigint             AS merchant,
           random()                                      AS r_status,
           random()                                      AS r_code,
           random()                                      AS r_amount,
           now() - random() * interval '90 days'         AS ts,
           random() * interval '20 seconds'              AS latency
    FROM generate_series(1, 200000) g
), shaped AS (
    SELECT *,
           CASE WHEN p2m AND merchant % 17 = 0 THEN 0.25 ELSE 0.08 END AS fail_p
    FROM base
)
INSERT INTO transactions (id, payer_id, payee_user_id, merchant_id, txn_type, amount_paise, status, failure_code, rrn, created_at, completed_at)
SELECT md5('txn' || g)::uuid,
       payer,
       CASE WHEN p2m THEN NULL WHEN payee = payer THEN payer % 5000 + 1 ELSE payee END,
       CASE WHEN p2m THEN merchant END,
       CASE WHEN p2m THEN 'P2M' ELSE 'P2P' END,
       CASE WHEN p2m THEN greatest(100, (exp(r_amount * 8) * 100)::bigint)
            ELSE greatest(1, round(exp(r_amount * 9))::bigint) * 100 END,
       CASE WHEN r_status < fail_p THEN 'FAILED' WHEN r_status < fail_p + 0.03 THEN 'PENDING' ELSE 'SUCCESS' END,
       CASE WHEN r_status < fail_p THEN
           (ARRAY['Z9','Z9','Z9','Z9','U30','U30','U30','ZM','ZM','ZM','U16','Z8','Z7','ZA','U69','XB','U28','RB','BT','YE','U67','XH','U90','YG','Z6'])[1 + floor(r_code * 25)::int]
       END,
       '6' || lpad(g::text, 11, '0'),
       ts,
       CASE WHEN r_status < fail_p OR r_status >= fail_p + 0.03 THEN ts + latency END
FROM shaped;

INSERT INTO refunds (id, transaction_id, amount_paise, reason, status, created_at)
SELECT md5('refund' || t.id)::uuid,
       t.id,
       CASE WHEN random() < 0.7 THEN t.amount_paise ELSE greatest(1, (t.amount_paise * (0.1 + random() * 0.8))::bigint) END,
       (ARRAY['Order cancelled','Item out of stock','Duplicate payment','Service not delivered','Customer complaint'])[1 + floor(random() * 5)::int],
       CASE WHEN random() < 0.92 THEN 'SUCCESS' WHEN random() < 0.5 THEN 'INITIATED' ELSE 'FAILED' END,
       t.created_at + random() * interval '5 days'
FROM transactions t
WHERE t.status = 'SUCCESS' AND t.txn_type = 'P2M'
ORDER BY t.id
LIMIT 6000;

INSERT INTO mandates (id, user_id, merchant_id, umn, frequency, max_amount_paise, status, start_date, end_date, created_at)
SELECT md5('mandate' || g)::uuid,
       1 + floor(random() * 5000)::bigint,
       1 + floor(random() * 300)::bigint,
       'UMN' || lpad(g::text, 10, '0') || '@fam',
       (ARRAY['MONTHLY','MONTHLY','MONTHLY','MONTHLY','WEEKLY','QUARTERLY','YEARLY','AS_PRESENTED','DAILY'])[1 + floor(random() * 9)::int],
       (ARRAY[14900, 19900, 49900, 99900, 149900, 299900, 500000, 1500000])[1 + floor(random() * 8)::int],
       CASE WHEN random() < 0.75 THEN 'ACTIVE' WHEN random() < 0.4 THEN 'PAUSED' WHEN random() < 0.6 THEN 'REVOKED' ELSE 'EXPIRED' END,
       start_day,
       start_day + 365,
       start_day - 1 + random() * interval '1 day'
FROM (
    SELECT g, (now() - random() * interval '400 days')::date AS start_day
    FROM generate_series(1, 8000) g
) s;

-- Each mandate gets several debit cycles; a cycle retries up to 4 attempts and stops at the first success.
WITH cycles AS (
    SELECT m.id AS mandate_id, m.max_amount_paise, c,
           m.created_at + c * interval '30 days' AS due_at,
           CASE WHEN r < 0.85 THEN 0 WHEN r < 0.93 THEN 1 WHEN r < 0.97 THEN 2 WHEN r < 0.99 THEN 3 ELSE 4 END AS fails,
           greatest(100, (m.max_amount_paise * (0.3 + random() * 0.7))::bigint) AS amount
    FROM mandates m
    CROSS JOIN LATERAL generate_series(1, 4) c
    CROSS JOIN LATERAL (SELECT random() + c * 0 AS r) rr
    WHERE m.created_at + c * interval '30 days' < now()
)
INSERT INTO mandate_executions (id, mandate_id, attempt, amount_paise, status, failure_code, notified_at, executed_at)
SELECT md5('exec' || cy.mandate_id || cy.c || a)::uuid,
       cy.mandate_id,
       a,
       cy.amount,
       CASE WHEN a <= cy.fails THEN 'FAILED' ELSE 'SUCCESS' END,
       CASE WHEN a <= cy.fails THEN (ARRAY['Z9','Z9','Z9','U30','U30','UM2','UM1','U67','U28','UM3'])[1 + floor(random() * 10)::int] END,
       cy.due_at - interval '26 hours',
       cy.due_at + (a - 1) * interval '1 day'
FROM cycles cy
CROSS JOIN LATERAL generate_series(1, least(cy.fails + 1, 4)) a;

ANALYZE;
