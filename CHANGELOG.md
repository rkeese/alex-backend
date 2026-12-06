# Changelog

## [Unreleased] - 2026-12-06

### Security
- **Mandantentrennung bei Vereinskonten:** `assigned_club_bank_id` und `creditor_account_id` eines Mitglieds werden jetzt gegen den eigenen Verein geprüft. Der SEPA-Export verwendet nur Zielkonten des eigenen Vereins (bisher konnte ein Konto eines anderen Vereins als Gläubigerkonto in der SEPA-Datei landen).

### Added
- **Mitgliedersuche (Backlog #1):** `GET /api/v1/members?q=…` durchsucht Mitgliedsnummer, Name, Adresse, E-Mail und Telefonnummern (alle Suchbegriffe müssen vorkommen, Groß-/Kleinschreibung egal).
  - `queries/members.sql` / `internal/database/members.sql.go` – neue Query `SearchMembers`
- **Automatische Mitgliedsnummer (Backlog #2):** Neuer Endpoint `GET /api/v1/members/next-number`. Bei `POST /api/v1/members` mit leerer `member_number` wird die nächste Nummer automatisch vergeben (Präfix bleibt, laufende Nummer wird mit führenden Nullen hochgezählt, z. B. `26-021-0042` → `26-021-0043`). Gleichzeitige Anlagen werden per Advisory-Lock serialisiert.
  - `internal/api/member_number.go` – Nummernlogik, Suchbegriff-Aufbereitung
  - `queries/members.sql` – neue Query `ListMemberNumbers`
  - `internal/api/members_handler.go` – `handleGetNextMemberNumber()`, automatische Vergabe in `handleCreateMember()`; `member_number` ist beim Ändern Pflicht
- **Zentrale Beitragsgruppen (Backlog #4):** Neue Tabelle `fee_groups` mit CRUD-Endpoints `/api/v1/fee-groups`. Mitglieder können einer Gruppe zugeordnet werden (`fee_group_id`), Betrag und Mittelzuordnung kommen dann aus der Gruppe. Die vier Gruppen aus dem Backlog werden für alle bestehenden und neuen Vereine angelegt.
  - `migrations/022_fee_groups_payer_collections.sql`, `queries/fee_groups.sql`, `internal/api/fee_groups_handler.go`
  - `internal/api/clubs_handler.go` – Standardgruppen beim Anlegen eines Vereins
- **Beitragszahler / Referenzperson (Backlog #3):** Neues Feld `members.fee_payer_member_id`. Beim SEPA-Einzug wird pro Zahler eine Buchung mit der Summe aller Beiträge erzeugt, der Verwendungszweck enthält die Namen. Validierung: gleicher Verein, nicht selbst, keine Ketten. Mitgliedsdaten enthalten `fee_group_*`, `fee_payer_*` und `fee_dependants`.
- **Zentrale Fälligkeit, Einzugshistorie und Nachzüge (Backlog #5):** Fälligkeit pro Verein (`/api/v1/finance/fee-settings`, Tabelle `club_fee_settings`). Jeder SEPA-Export wird gespeichert (`sepa_exports`, `fee_collections`), ein Beitragsjahr kann nicht doppelt eingezogen werden. Neue Endpoints für Export-Historie/Storno (`/api/v1/finance/sepa-exports`) und Einzüge/Rücknahme (`/api/v1/finance/fee-collections`). SEPA-Vorschau und -Erzeugung akzeptieren `fee_year` und `member_ids` (Nachzug einzelner Beiträge).
  - `internal/api/fee_collection.go` – Fälligkeitsberechnung und Zusammenfassung pro Zahler
  - `internal/api/sepa_handler.go` – SEPA-Handler (aus `finance_handler.go` verschoben und neu aufgebaut)
  - `queries/fees.sql` – `GetDueMembershipFees` ersetzt durch `ListFeeCandidates`, `ListSepaPayerAccounts` u. a.

### Fixed
- **SEPA-Folgelastschrift:** Der Datenbankwert `followup` wurde nicht in `RCUR` übersetzt (ungültige XML-Datei). `last` wird jetzt als `FNAL` ausgegeben. Verwendungszweck (140) und Name des Zahlungspflichtigen (70 Zeichen) werden auf die SEPA-Maximallänge gekürzt. (`internal/sepa/sepa.go`)
- **Lastschriftart wurde beim Speichern eines Mitglieds immer auf „Erstlastschrift“ zurückgesetzt.** Sie wird jetzt nur bei neuer IBAN oder neuer Mandatsreferenz zurückgesetzt. (`queries/members.sql` – `UpdateMemberBankAccount`)
- Fehlerhafter Test `TestGenerateSEPA` (Typvergleich `Decimal`) korrigiert.
- **Mitglieder ohne Beitragsdaten ließen sich nicht unverändert speichern** („Fee amount is required“ / „Zahlungsart erforderlich“), wenn das Frontend die Daten aus `GET` 1:1 zurückschickte (`fee_label: ""`, `fee_amount: 0`). Leere Beitragsfelder gelten jetzt als „nicht angegeben“; ohne vorhandenen Beitrag, Zahlungsart und Betrag > 0 wird kein Beitragsdatensatz angelegt. (Gefunden beim Test gegen eine Kopie der lokalen Datenbank.)
- Veraltete Tests im Paket `internal/api` an die aktuelle `NewServer`- und `CreateClubRequest`-Signatur angepasst.

### Changed
- **Einheitliches JSON-Fehlerformat (Backlog #7, Breaking Change für das Frontend):** Alle Fehlerantworten (HTTP ≥ 400) werden als `{"error", "code", "field?", "details?"}` geliefert. Datenbankfehler werden nicht mehr an den Client durchgereicht, sondern ins Server-Log geschrieben und in verständliche deutsche Meldungen übersetzt (Constraint-Verletzungen → `400`/`409` statt `500`).
  - `internal/api/errors.go` – Fehlerformat, Übersetzung von PostgreSQL-Fehlern, `JSONErrorMiddleware`
  - `internal/api/api.go` – Middleware um alle Routen gelegt
  - `internal/api/members_handler.go` – Eingabeprüfung vor dem Speichern (`validateMemberRequest`), deutsche Meldungen, leere Auswahlfelder werden als `NULL` gespeichert (Ursache des `members_marital_status_check`-Fehlers)
  - `internal/api/members_import_handler.go` – Zeilenfehler enthalten übersetzte statt roher DB-Meldungen
  - `internal/api/finance_handler.go` – SEPA-Validierungsfehler im neuen Format (`details` als Objekte)
- **Kein Lastschrifteinzug bei Ehren-, inaktiven, ausgetretenen und archivierten Mitgliedern (Backlog #6).**
  - `queries/fees.sql` – Filter nach `honorary`, `status`, `member_until` und `archived_at` (jetzt in `ListFeeCandidates`)
- Frontend-Leitfaden: `doc/20261206_frontend_backlog_changes.md`

## [Unreleased] - 2026-04-01

### Security
- **Brute-Force-Schutz implementiert:**
  - **Rate Limiting:** Auth-Endpoints (`/api/v1/auth/login`, `/api/v1/auth/register`) sind auf max. 10 Requests pro Minute pro IP limitiert. Bei Überschreitung wird HTTP 429 mit `Retry-After`-Header zurückgegeben.
    - `internal/api/ratelimit.go` – neuer IP-basierter Rate Limiter (Sliding Window)
    - `internal/api/api.go` – Auth-Routen mit Rate-Limiter-Middleware gewrappt
  - **Fehlversuch-Tracking:** Fehlgeschlagene Login-Versuche werden in der Datenbank gezählt (`failed_login_attempts`, `locked_until` Spalten).
    - `migrations/021_brute_force_protection.sql` – neue Spalten in `users`-Tabelle
    - `queries/users.sql` – neue Queries `IncrementFailedLoginAttempts`, `ResetFailedLoginAttempts`
  - **Automatische Account-Sperre:** Nach 5 fehlgeschlagenen Login-Versuchen wird der Account für 15 Minuten gesperrt. HTTP 429 mit `Retry-After`-Header und Fehlermeldung.
    - `internal/api/auth_handler.go` – `handleLogin()` prüft Lockout, zählt Fehlversuche, setzt bei Erfolg zurück
  - **Security-Logging:** Alle fehlgeschlagenen Login-Versuche werden mit E-Mail, IP-Adresse, Versuchsnummer und Lockout-Status geloggt.
    - `internal/api/auth_handler.go` – `log.Printf()` mit `SECURITY:`-Prefix
  - **Admin-Entsperrung:** Wenn ein Admin einen User entblockt (`is_blocked = false`), wird auch die Brute-Force-Sperre zurückgesetzt.
    - `internal/api/users_handler.go` – `handleUpdateUser()` ruft `ResetFailedLoginAttempts` auf
  - **ListUsers erweitert:** Admin-Endpoint `/api/v1/users` liefert nun auch `failed_login_attempts` und `locked_until` Felder.

### Added
- **Kontaktliste als PDF-Export:** Neuer Endpoint `GET /api/v1/members/contact-list/pdf` zum Download einer Kontaktliste aller Mitglieder als PDF (Querformat A4). Enthält Mitgliedsnummer, Name, Adresse, Telefon, Mobil und E-Mail.
  - `internal/pdf/contact_list.go` – PDF-Generator für die Kontaktliste
  - `internal/api/members_handler.go` – `handleExportMembersContactPDF()`
  - `internal/api/api.go` – Route registriert

### Fixed
- **Kontaktliste PDF: Mobilnummer wurde nicht angezeigt.** Das Frontend verwendet `phone2` für Mobilnummern, aber der PDF-Export las aus dem unbenutzten Feld `mobile`. Der PDF-Export liest nun `phone2` als Mobilnummer, sodass die im Frontend eingegebenen Mobilnummern korrekt im PDF erscheinen.
  - `internal/api/members_handler.go` – `handleExportMembersContactPDF()`: `m.Phone2.String` statt `m.Mobile.String`
- **Kontaktliste PDF: Textfelder-Encoding korrigiert.** Alle Textfelder werden nun korrekt über den Unicode-Translator (`tr()`) von gofpdf kodiert.
  - `internal/pdf/contact_list.go` – alle `CellFormat`-Aufrufe verwenden nun `tr()`
- **Login ist nicht mehr case-sensitiv:** E-Mail-Adressen werden bei Login, Registrierung, Einladung und Vorstandserstellung auf Kleinbuchstaben normalisiert (`strings.ToLower`). Damit funktioniert der Login jetzt unabhängig von Groß-/Kleinschreibung.
  - `internal/api/auth_handler.go` – `handleLogin()` und `handleRegister()`
  - `internal/api/invite_handler.go` – `handleInviteMember()`
  - `internal/api/board_handler.go` – `HandleCreateBoardMember()`
