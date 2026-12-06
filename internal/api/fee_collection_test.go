package api

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rkeese/alex-backend/internal/database"
	"github.com/stretchr/testify/assert"
)

func num(s string) pgtype.Numeric {
	var n pgtype.Numeric
	n.Scan(s)
	return n
}

func day(s string) pgtype.Date {
	t, _ := time.Parse("2006-01-02", s)
	return pgtype.Date{Time: t, Valid: true}
}

func candidate(id uuid.UUID, first, last string) database.ListFeeCandidatesRow {
	return database.ListFeeCandidatesRow{MemberID: uuidToPgtype(id), FirstName: first, LastName: last}
}

func account(id uuid.UUID, first, last string) database.ListSepaPayerAccountsRow {
	return database.ListSepaPayerAccountsRow{MemberID: uuidToPgtype(id), FirstName: first, LastName: last, NextDirectDebitType: "first"}
}

func TestComputeDueCollections_PayerAggregatesLinkedMembers(t *testing.T) {
	max, erika, tim, solo := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	cMax := candidate(max, "Max", "Mustermann")
	cMax.GroupAmount = num("110.00") // Ehepaare
	cErika := candidate(erika, "Erika", "Mustermann")
	cErika.FeePayerMemberID = uuidToPgtype(max) // partner: no own group -> 0 €, skipped
	cTim := candidate(tim, "Tim", "Mustermann")
	cTim.FeePayerMemberID = uuidToPgtype(max)
	cTim.GroupAmount = num("20.00")
	cSolo := candidate(solo, "Anna", "Allein")
	cSolo.FeeAmount = num("65.00")

	settings := &database.ClubFeeSetting{DueMonth: 3, DueDay: 1}
	got := computeDueCollections(
		[]database.ListFeeCandidatesRow{cErika, cTim, cMax, cSolo},
		[]database.ListSepaPayerAccountsRow{account(max, "Max", "Mustermann"), account(solo, "Anna", "Allein")},
		settings, time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC), 2027, nil)

	assert.Len(t, got, 2)
	assert.Equal(t, "Allein", got[0].Payer.LastName)
	assert.Equal(t, int64(6500), got[0].TotalCents)
	assert.Equal(t, "Mitgliedsbeitrag 2027", got[0].Remittance)

	family := got[1]
	assert.Equal(t, int64(13000), family.TotalCents)
	assert.Len(t, family.Items, 2)
	assert.Equal(t, "Max", family.Items[0].FirstName, "payer's own fee comes first")
	assert.Equal(t, "Mitgliedsbeitrag 2027: Max Mustermann, Tim Mustermann", family.Remittance)
}

func TestComputeDueCollections_DueDatesSelectionAndPaymentMethod(t *testing.T) {
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ca := candidate(a, "A", "A")
	ca.FeeAmount = num("30")
	cb := candidate(b, "B", "B")
	cb.FeeAmount = num("30")
	cb.MaturityDate = day("2027-06-01") // individual due date in fee year overrides central date
	cc := candidate(c, "C", "C")
	cc.FeeAmount = num("30")
	cd := candidate(d, "D", "D")
	cd.FeeAmount = num("30")
	cands := []database.ListFeeCandidatesRow{ca, cb, cc, cd}

	accC := account(c, "C", "C")
	accC.PaymentMethod = "transfer"
	accounts := []database.ListSepaPayerAccountsRow{account(a, "A", "A"), account(b, "B", "B"), accC}
	settings := &database.ClubFeeSetting{DueMonth: 3, DueDay: 1}

	// A due (central date), B not yet due, C pays by transfer, D has no mandate.
	got := computeDueCollections(cands, accounts, settings, time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC), 2027, nil)
	assert.Len(t, got, 1)
	assert.Equal(t, "A", got[0].Payer.FirstName)

	// Before the central due date nothing is due.
	assert.Empty(t, computeDueCollections(cands, accounts, settings, time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC), 2027, nil))

	// Individual collection: only selected members.
	got = computeDueCollections(cands, accounts, settings, time.Date(2027, 7, 1, 0, 0, 0, 0, time.UTC), 2027, map[uuid.UUID]bool{b: true})
	assert.Len(t, got, 1)
	assert.Equal(t, "B", got[0].Payer.FirstName)

	// Without central setting the individual maturity date applies (legacy behaviour).
	got = computeDueCollections(cands, accounts, nil, time.Date(2027, 7, 1, 0, 0, 0, 0, time.UTC), 2027, nil)
	assert.Len(t, got, 1)
	assert.Equal(t, "B", got[0].Payer.FirstName)
}

func TestCentralDueDateClampsDay(t *testing.T) {
	settings := &database.ClubFeeSetting{DueMonth: 2, DueDay: 30}
	assert.Equal(t, time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC), centralDueDate(2027, settings))
	assert.Equal(t, time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), centralDueDate(2028, settings))
}

func TestValidateFeeSettingsAndGroups(t *testing.T) {
	i := func(v int) *int { return &v }
	assert.Empty(t, validateFeeSettings(FeeSettingsRequest{DueMonth: i(2), DueDay: i(29)}))
	assert.Equal(t, "due_day", validateFeeSettings(FeeSettingsRequest{DueMonth: i(4), DueDay: i(31)})[0].Field)
	assert.Equal(t, "due_month", validateFeeSettings(FeeSettingsRequest{DueMonth: i(13), DueDay: i(1)})[0].Field)

	amount := 20.0
	req := FeeGroupRequest{Name: " Schüler ", Amount: &amount, MinAge: i(17), MaxAge: i(12)}
	errs := validateFeeGroupRequest(&req)
	assert.Len(t, errs, 1)
	assert.Equal(t, "max_age", errs[0].Field)
	assert.Equal(t, "Schüler", req.Name)
	assert.Len(t, validateFeeGroupRequest(&FeeGroupRequest{}), 2)
}
