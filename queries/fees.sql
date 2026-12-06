-- name: CreateMembershipFee :one
INSERT INTO membership_fees (
  member_id, fee_label, fee_type, assignment, amount, period,
  maturity_date, payment_method, starts_at, ends_at,
  creditor_account_id
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
)
ON CONFLICT (member_id, starts_at) DO UPDATE SET
  fee_label = EXCLUDED.fee_label,
  fee_type = EXCLUDED.fee_type,
  assignment = EXCLUDED.assignment,
  amount = EXCLUDED.amount,
  period = EXCLUDED.period,
  maturity_date = EXCLUDED.maturity_date,
  payment_method = EXCLUDED.payment_method,
  ends_at = EXCLUDED.ends_at,
  creditor_account_id = EXCLUDED.creditor_account_id,
  updated_at = NOW()
RETURNING *;

-- name: ListMembershipFees :many
SELECT * FROM membership_fees
WHERE member_id = $1
ORDER BY starts_at DESC;

-- name: ListFeeCandidates :many
-- Members whose fee for the given year has not been collected yet.
-- No collection from honorary members, inactive (resigned) members or members who left before the reference date.
SELECT
  m.id AS member_id,
  m.first_name,
  m.last_name,
  m.fee_payer_member_id,
  fg.amount AS group_amount,
  COALESCE(fg.name, '') AS group_name,
  f.amount AS fee_amount,
  COALESCE(f.fee_label, '') AS fee_label,
  f.maturity_date,
  f.ends_at
FROM members m
LEFT JOIN fee_groups fg ON fg.id = m.fee_group_id
LEFT JOIN (
  SELECT DISTINCT ON (member_id) member_id, amount, fee_label, maturity_date, ends_at
  FROM membership_fees
  ORDER BY member_id, starts_at DESC
) f ON f.member_id = m.id
WHERE m.club_id = sqlc.arg('club_id')
  AND m.honorary = FALSE
  AND m.status NOT IN ('honorary', 'inactive')
  AND (m.member_until IS NULL OR m.member_until >= sqlc.arg('reference_date')::date)
  -- No fee for years before the member joined
  AND (m.joined_at IS NULL OR m.joined_at <= make_date(sqlc.arg('fee_year')::int, 12, 31))
  AND m.archived_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM fee_collections fc
    WHERE fc.member_id = m.id AND fc.fee_year = sqlc.arg('fee_year')::int
  )
ORDER BY m.last_name, m.first_name;

-- name: ListSepaPayerAccounts :many
-- Latest bank account with SEPA mandate per member, the member's payment method and the target club account.
SELECT
  m.id AS member_id,
  m.first_name,
  m.last_name,
  b.id AS bank_account_id,
  b.account_holder,
  b.iban,
  b.bic,
  b.mandate_reference,
  b.mandate_issued_at,
  b.next_direct_debit_type,
  COALESCE(f.payment_method, '') AS payment_method,
  cba.name AS target_bank_name,
  cba.iban::text AS target_iban,
  COALESCE(cba.bic, '')::text AS target_bic,
  cba.creditor_id::text AS target_creditor_id,
  cba.account_holder::text AS target_account_holder
FROM members m
JOIN (
  SELECT DISTINCT ON (member_id) *
  FROM member_bank_accounts
  WHERE sepa_mandate_available = TRUE
  ORDER BY member_id, created_at DESC
) b ON b.member_id = m.id
LEFT JOIN (
  SELECT DISTINCT ON (member_id) member_id, payment_method, creditor_account_id
  FROM membership_fees
  ORDER BY member_id, starts_at DESC
) f ON f.member_id = m.id
JOIN club_bank_accounts cba ON cba.club_id = m.club_id
  AND cba.id = COALESCE(f.creditor_account_id, m.assigned_club_bank_id, (SELECT id FROM club_bank_accounts WHERE club_id = m.club_id AND is_default = TRUE LIMIT 1))
WHERE m.club_id = $1;

-- name: CreateSepaExport :one
INSERT INTO sepa_exports (club_id, execution_date, fee_year, transaction_count, total_amount)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: CreateFeeCollection :exec
INSERT INTO fee_collections (
  club_id, sepa_export_id, member_id, payer_member_id, payer_bank_account_id,
  fee_year, amount, sequence_type, collection_date
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9
);

-- name: MarkBankAccountCollected :exec
-- After the first collection the mandate switches from "first" to "followup".
UPDATE member_bank_accounts
SET
  next_direct_debit_type = CASE WHEN next_direct_debit_type = 'first' THEN 'followup' ELSE next_direct_debit_type END,
  last_used_at = $2,
  updated_at = NOW()
WHERE id = $1;

-- name: ListSepaExports :many
SELECT * FROM sepa_exports
WHERE club_id = $1
ORDER BY created_at DESC;

-- name: GetSepaExport :one
SELECT * FROM sepa_exports
WHERE id = $1 AND club_id = $2;

-- name: ResetBankAccountsOfExport :exec
-- Undo the first -> followup switch for accounts that were debited with "first" in this export.
UPDATE member_bank_accounts
SET next_direct_debit_type = 'first', updated_at = NOW()
WHERE id IN (
  SELECT payer_bank_account_id FROM fee_collections
  WHERE sepa_export_id = $1 AND sequence_type = 'first' AND payer_bank_account_id IS NOT NULL
);

-- name: DeleteSepaExport :exec
DELETE FROM sepa_exports
WHERE id = $1 AND club_id = $2;

-- name: ListFeeCollections :many
SELECT
  fc.id,
  fc.sepa_export_id,
  fc.member_id,
  m.member_number,
  m.first_name,
  m.last_name,
  fc.payer_member_id,
  COALESCE(p.first_name, '') AS payer_first_name,
  COALESCE(p.last_name, '') AS payer_last_name,
  fc.fee_year,
  fc.amount,
  fc.sequence_type,
  fc.collection_date,
  fc.created_at
FROM fee_collections fc
JOIN members m ON m.id = fc.member_id
LEFT JOIN members p ON p.id = fc.payer_member_id
WHERE fc.club_id = $1 AND fc.fee_year = $2
ORDER BY m.last_name, m.first_name;

-- name: GetFeeCollection :one
SELECT * FROM fee_collections
WHERE id = $1 AND club_id = $2;

-- name: DeleteFeeCollection :exec
DELETE FROM fee_collections
WHERE id = $1 AND club_id = $2;

-- name: ResetBankAccountToFirst :exec
UPDATE member_bank_accounts
SET next_direct_debit_type = 'first', updated_at = NOW()
WHERE id = $1;