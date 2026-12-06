package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Error codes returned in the "code" field of APIError.
const (
	ErrCodeBadRequest   = "bad_request"
	ErrCodeValidation   = "validation_error"
	ErrCodeUnauthorized = "unauthorized"
	ErrCodeForbidden    = "forbidden"
	ErrCodeNotFound     = "not_found"
	ErrCodeConflict     = "conflict"
	ErrCodeDuplicate    = "duplicate"
	ErrCodeInvalidValue = "invalid_value"
	ErrCodeRequired     = "required"
	ErrCodeReference    = "reference_error"
	ErrCodeInUse        = "in_use"
	ErrCodeRateLimited  = "rate_limited"
	ErrCodeInternal     = "internal_error"
)

const (
	msgInternalError    = "Es ist ein interner Fehler aufgetreten. Bitte versuchen Sie es später erneut."
	msgValidationFailed = "Bitte überprüfen Sie Ihre Eingaben."

	sqlStateUniqueViolate = "23505"
	sqlStateCheckViolate  = "23514"
	sqlStateFKViolate     = "23503"
	sqlStateNotNull       = "23502"
)

// APIError is the uniform JSON error body returned by all endpoints.
type APIError struct {
	Error   string       `json:"error"`
	Code    string       `json:"code"`
	Field   string       `json:"field,omitempty"`
	Details []FieldError `json:"details,omitempty"`
}

// FieldError describes a single problem, optionally bound to a request field.
type FieldError struct {
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func writeAPIError(w http.ResponseWriter, status int, apiErr APIError) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Del("Content-Length")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(apiErr)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeAPIError(w, status, APIError{Error: message, Code: code})
}

func writeValidationErrors(w http.ResponseWriter, details []FieldError) {
	apiErr := APIError{Error: msgValidationFailed, Code: ErrCodeValidation, Details: details}
	if len(details) == 1 {
		apiErr.Error = details[0].Message
		apiErr.Field = details[0].Field
	}
	writeAPIError(w, http.StatusBadRequest, apiErr)
}

// writeDBError logs the technical error and sends a user-friendly translation.
func writeDBError(w http.ResponseWriter, r *http.Request, err error, action string) {
	log.Printf("ERROR %s %s: %s: %v", r.Method, r.URL.Path, action, err)
	status, apiErr := translateDBError(err)
	writeAPIError(w, status, apiErr)
}

// dbErrorMessage returns only the user-facing message for a database error.
func dbErrorMessage(err error) string {
	_, apiErr := translateDBError(err)
	return apiErr.Error
}

func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

type constraintInfo struct {
	field   string
	message string
}

// Known constraints with a specific, user-friendly explanation.
var constraintMessages = map[string]constraintInfo{
	// members
	"members_gender_check":              {"gender", "Ungültiges Geschlecht. Erlaubt sind: unbekannt (unknown), männlich (m), weiblich (f), divers (d)."},
	"members_status_check":              {"status", "Ungültiger Mitgliedsstatus. Erlaubt sind: aktiv (active), passiv (passive), Ehrenmitglied (honorary), inaktiv (inactive)."},
	"members_salutation_check":          {"salutation", "Ungültige Anrede. Erlaubt sind: Herr (mr), Frau (ms), Divers (div), Firma (company)."},
	"members_marital_status_check":      {"marital_status", "Ungültiger Familienstand. Erlaubt sind: ledig (single), verheiratet (married), geschieden (divorced), verwitwet (widowed)."},
	"members_club_id_member_number_key": {"member_number", "Diese Mitgliedsnummer ist in diesem Verein bereits vergeben."},
	// member bank accounts
	"member_bank_accounts_iban_check":                   {"iban", "Die IBAN ist ungültig. Bitte ohne Leerzeichen und in Großbuchstaben eingeben (z. B. DE02120300000000202051)."},
	"member_bank_accounts_bic_check":                    {"bic", "Die BIC ist ungültig."},
	"member_bank_accounts_member_id_iban_key":           {"iban", "Diese IBAN ist für das Mitglied bereits hinterlegt."},
	"member_bank_accounts_mandate_kind_check":           {"mandate_kind", "Ungültige Mandatsart. Erlaubt sind: wiederkehrend (open_ended), einmalig (one_time), letztmalig (last)."},
	"member_bank_accounts_next_direct_debit_type_check": {"next_direct_debit_type", "Ungültige Art der nächsten Lastschrift. Erlaubt sind: first, followup, last."},
	// membership fees
	"membership_fees_assignment_check":        {"fee_assignment", "Ungültige Mittelzuordnung. Erlaubt sind: 1_ideel, 2_vermoegen, 3_zweckbetrieb, 4_wirtschaft, 9_sammelposten."},
	"membership_fees_amount_check":            {"fee_amount", "Der Beitrag darf nicht negativ sein."},
	"membership_fees_period_check":            {"fee_period", "Ungültiger Beitragszeitraum. Erlaubt sind: monatlich (monthly), vierteljährlich (quarterly), halbjährlich (half_yearly), jährlich (yearly)."},
	"membership_fees_payment_method_check":    {"payment_method", "Ungültige Zahlungsart. Erlaubt sind: Lastschrift (sepa), Rechnung (invoice), Überweisung (transfer), bar (cash)."},
	"membership_fees_member_id_starts_at_key": {"fee_starts_at", "Für dieses Mitglied existiert bereits ein Beitrag mit diesem Startdatum."},
	// fee groups, fee payer, collections
	"fee_groups_club_id_name_key":            {"name", "Eine Beitragsgruppe mit dieser Bezeichnung existiert bereits."},
	"fee_groups_age_range_check":             {"max_age", "Das Höchstalter muss größer oder gleich dem Mindestalter sein."},
	"members_fee_payer_not_self_check":       {"fee_payer_member_id", "Ein Mitglied kann nicht sein eigener Beitragszahler sein."},
	"fee_collections_member_id_fee_year_key": {"member_ids", "Der Beitrag wurde für dieses Jahr bereits eingezogen."},
	// clubs, users, finance
	"clubs_type_check":            {"type", "Ungültiger Vereinstyp."},
	"clubs_name_key":              {"name", "Ein Verein mit diesem Namen existiert bereits."},
	"clubs_number_key":            {"number", "Ein Verein mit dieser Vereinsnummer existiert bereits."},
	"users_email_key":             {"email", "Diese E-Mail-Adresse wird bereits verwendet."},
	"receipts_club_id_number_key": {"number", "Diese Belegnummer ist bereits vergeben."},
	"receipts_type_check":         {"type", "Ungültige Belegart. Erlaubt sind: Einnahme (income), Ausgabe (expense)."},
}

// translateDBError maps a database error to an HTTP status and a user-friendly APIError.
func translateDBError(err error) (int, APIError) {
	if errors.Is(err, pgx.ErrNoRows) {
		return http.StatusNotFound, APIError{Error: "Der angeforderte Datensatz wurde nicht gefunden.", Code: ErrCodeNotFound}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return translatePgError(pgErr.Code, pgErr.ConstraintName, pgErr.ColumnName, pgErr.Message)
	}
	return http.StatusInternalServerError, APIError{Error: msgInternalError, Code: ErrCodeInternal}
}

func translatePgError(sqlState, constraint, column, pgMessage string) (int, APIError) {
	info, known := constraintMessages[constraint]
	switch sqlState {
	case sqlStateUniqueViolate:
		if known {
			return http.StatusConflict, APIError{Error: info.message, Code: ErrCodeDuplicate, Field: info.field}
		}
		return http.StatusConflict, APIError{Error: "Ein Datensatz mit diesen Werten existiert bereits.", Code: ErrCodeDuplicate}
	case sqlStateCheckViolate:
		if known {
			return http.StatusBadRequest, APIError{Error: info.message, Code: ErrCodeInvalidValue, Field: info.field}
		}
		return http.StatusBadRequest, APIError{Error: "Ein Feld enthält einen unzulässigen Wert.", Code: ErrCodeInvalidValue}
	case sqlStateNotNull:
		if column != "" {
			return http.StatusBadRequest, APIError{Error: "Pflichtfeld fehlt: " + column, Code: ErrCodeRequired, Field: column}
		}
		return http.StatusBadRequest, APIError{Error: "Ein Pflichtfeld fehlt.", Code: ErrCodeRequired}
	case sqlStateFKViolate:
		if strings.Contains(pgMessage, "update or delete") {
			return http.StatusConflict, APIError{Error: "Der Datensatz kann nicht gelöscht oder geändert werden, da er noch von anderen Daten verwendet wird.", Code: ErrCodeInUse}
		}
		return http.StatusBadRequest, APIError{Error: "Ein verknüpfter Datensatz (z. B. Bankkonto oder Mitglied) wurde nicht gefunden.", Code: ErrCodeReference}
	case "22001":
		return http.StatusBadRequest, APIError{Error: "Ein eingegebener Text ist zu lang.", Code: ErrCodeInvalidValue}
	case "22003":
		return http.StatusBadRequest, APIError{Error: "Ein eingegebener Zahlenwert ist zu groß.", Code: ErrCodeInvalidValue}
	case "22007", "22008":
		return http.StatusBadRequest, APIError{Error: "Ein Datum hat ein ungültiges Format.", Code: ErrCodeInvalidValue}
	case "22P02":
		return http.StatusBadRequest, APIError{Error: "Ein Feld hat ein ungültiges Format.", Code: ErrCodeInvalidValue}
	}
	return http.StatusInternalServerError, APIError{Error: msgInternalError, Code: ErrCodeInternal}
}

var (
	reSQLState   = regexp.MustCompile(`SQLSTATE (\w{5})`)
	reConstraint = regexp.MustCompile(`onstraint [»"]([^«"]+)[«"]`)
	reColumn     = regexp.MustCompile(`(?:column|Spalte) [»"]([^«"]+)[«"]`)
)

// translateLeakedDBMessage translates plain-text messages that still contain raw
// PostgreSQL errors (e.g. "Failed to x: ERROR: ... (SQLSTATE 23514)").
func translateLeakedDBMessage(message string) (int, APIError, bool) {
	m := reSQLState.FindStringSubmatch(message)
	if m == nil {
		return 0, APIError{}, false
	}
	var constraint, column string
	if c := reConstraint.FindStringSubmatch(message); c != nil {
		constraint = c[1]
	}
	if c := reColumn.FindStringSubmatch(message); c != nil {
		column = c[1]
	}
	status, apiErr := translatePgError(m[1], constraint, column, message)
	return status, apiErr, true
}

func defaultErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return ErrCodeBadRequest
	case http.StatusUnauthorized:
		return ErrCodeUnauthorized
	case http.StatusForbidden:
		return ErrCodeForbidden
	case http.StatusNotFound:
		return ErrCodeNotFound
	case http.StatusConflict:
		return ErrCodeConflict
	case http.StatusTooManyRequests:
		return ErrCodeRateLimited
	}
	if status >= 500 {
		return ErrCodeInternal
	}
	return ErrCodeBadRequest
}

// errorCaptureWriter buffers plain-text error responses (as written by http.Error)
// so they can be re-emitted as JSON.
type errorCaptureWriter struct {
	http.ResponseWriter
	wroteHeader bool
	capturing   bool
	status      int
	buf         bytes.Buffer
}

func (w *errorCaptureWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	ct := w.Header().Get("Content-Type")
	if code >= 400 && (ct == "" || strings.HasPrefix(ct, "text/plain")) {
		w.capturing = true
		w.status = code
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *errorCaptureWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.capturing {
		return w.buf.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *errorCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// JSONErrorMiddleware converts all plain-text error responses into the uniform
// JSON error format and replaces leaked database errors with readable messages.
func JSONErrorMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &errorCaptureWriter{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		if !cw.capturing {
			return
		}

		message := strings.TrimSpace(cw.buf.String())
		status := cw.status
		apiErr := APIError{Error: message, Code: defaultErrorCode(status)}

		if translatedStatus, translated, ok := translateLeakedDBMessage(message); ok {
			log.Printf("ERROR %s %s: %s", r.Method, r.URL.Path, message)
			status, apiErr = translatedStatus, translated
		} else if apiErr.Error == "" {
			apiErr.Error = http.StatusText(status)
		}

		w.Header().Del("X-Content-Type-Options")
		writeAPIError(w, status, apiErr)
	})
}
