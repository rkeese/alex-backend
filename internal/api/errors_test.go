package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

func serveThroughJSONErrorMiddleware(h http.HandlerFunc) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	JSONErrorMiddleware(h).ServeHTTP(rr, httptest.NewRequest("POST", "/api/v1/members", nil))
	return rr
}

func decodeAPIError(t *testing.T, rr *httptest.ResponseRecorder) APIError {
	t.Helper()
	assert.Contains(t, rr.Header().Get("Content-Type"), "application/json")
	var apiErr APIError
	assert.NoError(t, json.Unmarshal(rr.Body.Bytes(), &apiErr))
	return apiErr
}

func TestJSONErrorMiddleware_TranslatesLeakedDBError(t *testing.T) {
	rr := serveThroughJSONErrorMiddleware(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `Failed to create member: ERROR: new row for relation "members" violates check constraint "members_marital_status_check" (SQLSTATE 23514)`, http.StatusInternalServerError)
	})

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	apiErr := decodeAPIError(t, rr)
	assert.Equal(t, ErrCodeInvalidValue, apiErr.Code)
	assert.Equal(t, "marital_status", apiErr.Field)
	assert.Contains(t, apiErr.Error, "Familienstand")
	assert.NotContains(t, rr.Body.String(), "SQLSTATE")
}

func TestJSONErrorMiddleware_WrapsPlainTextErrors(t *testing.T) {
	rr := serveThroughJSONErrorMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many requests, please try again later", http.StatusTooManyRequests)
	})

	assert.Equal(t, http.StatusTooManyRequests, rr.Code)
	assert.Equal(t, "60", rr.Header().Get("Retry-After"))
	apiErr := decodeAPIError(t, rr)
	assert.Equal(t, ErrCodeRateLimited, apiErr.Code)
	assert.Equal(t, "Too many requests, please try again later", apiErr.Error)
}

func TestJSONErrorMiddleware_PassesThroughNonErrorsAndJSONErrors(t *testing.T) {
	rr := serveThroughJSONErrorMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Write([]byte("%PDF-1.4"))
	})
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "%PDF-1.4", rr.Body.String())

	rr = serveThroughJSONErrorMiddleware(func(w http.ResponseWriter, r *http.Request) {
		writeValidationErrors(w, []FieldError{{Field: "first_name", Message: "Vorname ist ein Pflichtfeld."}})
	})
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	apiErr := decodeAPIError(t, rr)
	assert.Equal(t, "first_name", apiErr.Field)
	assert.Len(t, apiErr.Details, 1)
}

func TestTranslateDBError(t *testing.T) {
	status, apiErr := translateDBError(&pgconn.PgError{Code: "23505", ConstraintName: "members_club_id_member_number_key"})
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, ErrCodeDuplicate, apiErr.Code)
	assert.Equal(t, "member_number", apiErr.Field)

	status, apiErr = translateDBError(&pgconn.PgError{Code: "23503", Message: `update or delete on table "members" violates foreign key constraint`})
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, ErrCodeInUse, apiErr.Code)

	status, apiErr = translateDBError(&pgconn.PgError{Code: "XX000", Message: "secret internals"})
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.NotContains(t, apiErr.Error, "secret")

	// German PostgreSQL server messages
	status, apiErr, ok := translateLeakedDBMessage(`Failed: FEHLER: doppelter Schlüsselwert verletzt Unique-Constraint »members_club_id_member_number_key« (SQLSTATE 23505)`)
	assert.True(t, ok)
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "member_number", apiErr.Field)
}

func TestValidateMemberRequest(t *testing.T) {
	empty := ""
	valid := func() CreateMemberRequest {
		d := "2000-01-01"
		addr := "x"
		return CreateMemberRequest{
			FirstName: "Max", LastName: "Muster", Status: "active",
			BirthDate: &d, JoinedAt: &d, StreetHouseNumber: &addr, PostalCode: &addr, City: &addr,
		}
	}

	// Empty selections (root cause of the marital_status CHECK violation) become NULL.
	req := valid()
	req.MaritalStatus, req.Salutation, req.FeePeriod, req.FeeLabel = &empty, &empty, &empty, &empty
	assert.Empty(t, validateMemberRequest(&req, true))
	assert.Nil(t, req.MaritalStatus)
	assert.Nil(t, req.Salutation)
	assert.Nil(t, req.FeePeriod)
	assert.Nil(t, req.FeeLabel, "empty fee label from GET must not count as fee change")

	bad := "verheiratet"
	badDate := "01.01.2000"
	req = valid()
	req.MaritalStatus = &bad
	req.FeeMaturity = &badDate
	req.FirstName = " "
	errs := validateMemberRequest(&req, true)
	fields := []string{}
	for _, e := range errs {
		fields = append(fields, e.Field)
	}
	assert.ElementsMatch(t, []string{"first_name", "marital_status", "fee_maturity"}, fields)

	// Address and dates are only mandatory on create; member number only on update (auto-assigned on create).
	req = CreateMemberRequest{FirstName: "Max", LastName: "Muster", Status: "passive", MemberNumber: "26-021-0001"}
	assert.Empty(t, validateMemberRequest(&req, false))
	assert.Len(t, validateMemberRequest(&req, true), 5)

	req = CreateMemberRequest{FirstName: "Max", LastName: "Muster", Status: "passive", MemberNumber: "  "}
	errs = validateMemberRequest(&req, false)
	assert.Len(t, errs, 1)
	assert.Equal(t, "member_number", errs[0].Field)
}

func TestNextMemberNumber(t *testing.T) {
	tests := []struct {
		name     string
		existing []string
		want     string
	}{
		{"increments last part, keeps prefix and padding", []string{"26-021-0001", "26-021-0042", "26-021-0007"}, "26-021-0043"},
		{"padding grows on overflow", []string{"26-021-9999"}, "26-021-10000"},
		{"most common prefix wins over single outlier", []string{"26-021-0001", "26-021-0002", "99-999-0500"}, "26-021-0003"},
		{"ignores numbers without trailing digits", []string{"", "abc", "26-021-0003"}, "26-021-0004"},
		{"plain numbers", []string{"7", "12"}, "13"},
		{"no usable numbers", []string{"", "abc"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, nextMemberNumber(tc.existing))
		})
	}
	assert.Equal(t, "26-021-0001", firstMemberNumber("26-021"))
	assert.Equal(t, "0001", firstMemberNumber(" "))
}

func TestSearchTerms(t *testing.T) {
	assert.Equal(t, []string{"Max", "Muster"}, searchTerms("  Max   Muster "))
	assert.Equal(t, []string{`100\%`, `a\_b`, `c\\d`}, searchTerms(`100% a_b c\d`))
	assert.Empty(t, searchTerms("   "))
}
