-- name: ListFeeGroups :many
SELECT * FROM fee_groups
WHERE club_id = $1
ORDER BY sort_order, name;

-- name: GetFeeGroup :one
SELECT * FROM fee_groups
WHERE id = $1 AND club_id = $2;

-- name: CreateFeeGroup :one
INSERT INTO fee_groups (
  club_id, name, description, amount, assignment, min_age, max_age, is_active, sort_order
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: UpdateFeeGroup :one
UPDATE fee_groups
SET
  name = $3,
  description = $4,
  amount = $5,
  assignment = $6,
  min_age = $7,
  max_age = $8,
  is_active = $9,
  sort_order = $10,
  updated_at = NOW()
WHERE id = $1 AND club_id = $2
RETURNING *;

-- name: DeleteFeeGroup :exec
DELETE FROM fee_groups
WHERE id = $1 AND club_id = $2;

-- name: CountFeeGroupMembers :one
SELECT COUNT(*) FROM members
WHERE fee_group_id = $1;

-- name: SeedDefaultFeeGroups :exec
INSERT INTO fee_groups (club_id, name, description, amount, min_age, max_age, sort_order)
SELECT sqlc.arg('club_id')::uuid, g.name, g.description, g.amount, g.min_age, g.max_age, g.sort_order
FROM (VALUES
  ('Schüler/Jugendliche', 'Schüler und Jugendliche von 12 bis 16 Jahre', 20.00::numeric, 12, 16, 10),
  ('Junioren/Azubis/Studenten', 'Junioren, Azubis und Studenten von 17 bis 25 Jahre', 30.00::numeric, 17, 25, 20),
  ('Erwachsene', 'Erwachsene', 65.00::numeric, 26, NULL::int, 30),
  ('Ehepaare', 'Ehepaare (ein Partner zahlt, der andere wird mit ihm als Zahler verknüpft)', 110.00::numeric, NULL::int, NULL::int, 40)
) AS g(name, description, amount, min_age, max_age, sort_order)
ON CONFLICT (club_id, name) DO NOTHING;

-- name: GetClubFeeSettings :one
SELECT * FROM club_fee_settings
WHERE club_id = $1;

-- name: UpsertClubFeeSettings :one
INSERT INTO club_fee_settings (club_id, due_month, due_day)
VALUES ($1, $2, $3)
ON CONFLICT (club_id) DO UPDATE SET
  due_month = EXCLUDED.due_month,
  due_day = EXCLUDED.due_day,
  updated_at = NOW()
RETURNING *;

-- name: DeleteClubFeeSettings :exec
DELETE FROM club_fee_settings
WHERE club_id = $1;
