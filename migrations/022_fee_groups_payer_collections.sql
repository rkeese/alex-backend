-- Migration 022: Fee groups, fee payer reference, central due date and collection history
-- Backlog #3 (fee payer), #4 (fee groups), #5 (central due date / collection history)

-- #4 Central fee groups (yearly amounts)
CREATE TABLE IF NOT EXISTS fee_groups (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  club_id UUID NOT NULL REFERENCES clubs(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  description TEXT,
  amount NUMERIC(10, 2) NOT NULL CHECK (amount >= 0),
  assignment TEXT NOT NULL DEFAULT '1_ideel' CHECK (assignment IN (
    '1_ideel', '2_vermoegen', '3_zweckbetrieb', '4_wirtschaft', '9_sammelposten'
  )),
  min_age INT CHECK (min_age IS NULL OR min_age >= 0),
  max_age INT CHECK (max_age IS NULL OR max_age >= 0),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  sort_order INT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (club_id, name),
  CONSTRAINT fee_groups_age_range_check CHECK (min_age IS NULL OR max_age IS NULL OR min_age <= max_age)
);

-- Default groups for all existing clubs (new clubs get them on creation)
INSERT INTO fee_groups (club_id, name, description, amount, min_age, max_age, sort_order)
SELECT c.id, g.name, g.description, g.amount, g.min_age, g.max_age, g.sort_order
FROM clubs c
CROSS JOIN (VALUES
  ('Schüler/Jugendliche', 'Schüler und Jugendliche von 12 bis 16 Jahre', 20.00, 12, 16, 10),
  ('Junioren/Azubis/Studenten', 'Junioren, Azubis und Studenten von 17 bis 25 Jahre', 30.00, 17, 25, 20),
  ('Erwachsene', 'Erwachsene', 65.00, 26, NULL, 30),
  ('Ehepaare', 'Ehepaare (ein Partner zahlt, der andere wird mit ihm als Zahler verknüpft)', 110.00, NULL, NULL, 40)
) AS g(name, description, amount, min_age, max_age, sort_order)
ON CONFLICT (club_id, name) DO NOTHING;

-- #3 / #4 Member references
ALTER TABLE members ADD COLUMN IF NOT EXISTS fee_group_id UUID REFERENCES fee_groups(id) ON DELETE SET NULL;
ALTER TABLE members ADD COLUMN IF NOT EXISTS fee_payer_member_id UUID REFERENCES members(id) ON DELETE SET NULL;
ALTER TABLE members ADD CONSTRAINT members_fee_payer_not_self_check CHECK (fee_payer_member_id IS NULL OR fee_payer_member_id <> id);
CREATE INDEX IF NOT EXISTS idx_members_fee_payer ON members (fee_payer_member_id) WHERE fee_payer_member_id IS NOT NULL;

-- #5 Central due date per club (yearly). NULL = not configured (individual maturity dates apply).
CREATE TABLE IF NOT EXISTS club_fee_settings (
  club_id UUID PRIMARY KEY REFERENCES clubs(id) ON DELETE CASCADE,
  due_month SMALLINT NOT NULL CHECK (due_month BETWEEN 1 AND 12),
  due_day SMALLINT NOT NULL CHECK (due_day BETWEEN 1 AND 31),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- #5 SEPA exports and collection history (prevents collecting a fee year twice)
CREATE TABLE IF NOT EXISTS sepa_exports (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  club_id UUID NOT NULL REFERENCES clubs(id) ON DELETE CASCADE,
  execution_date DATE NOT NULL,
  fee_year INT NOT NULL,
  transaction_count INT NOT NULL,
  total_amount NUMERIC(12, 2) NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS fee_collections (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  club_id UUID NOT NULL REFERENCES clubs(id) ON DELETE CASCADE,
  sepa_export_id UUID NOT NULL REFERENCES sepa_exports(id) ON DELETE CASCADE,
  member_id UUID NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  -- SET NULL keeps the collection record of linked members when the payer is deleted (no double collection)
  payer_member_id UUID REFERENCES members(id) ON DELETE SET NULL,
  payer_bank_account_id UUID REFERENCES member_bank_accounts(id) ON DELETE SET NULL,
  fee_year INT NOT NULL,
  amount NUMERIC(10, 2) NOT NULL,
  sequence_type TEXT NOT NULL,
  collection_date DATE NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (member_id, fee_year)
);
CREATE INDEX IF NOT EXISTS idx_fee_collections_export ON fee_collections (sepa_export_id);
CREATE INDEX IF NOT EXISTS idx_fee_collections_club_year ON fee_collections (club_id, fee_year);
