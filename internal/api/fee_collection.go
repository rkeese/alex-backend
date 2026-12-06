package api

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rkeese/alex-backend/internal/database"
)

// collectionItem is the fee of one member that is collected via a payer.
type collectionItem struct {
	MemberID    pgtype.UUID
	FirstName   string
	LastName    string
	AmountCents int64
}

// payerCollection is one SEPA transaction: the payer's account is debited with
// the sum of the own fee and the fees of all linked members (backlog #3).
type payerCollection struct {
	Payer      database.ListSepaPayerAccountsRow
	Items      []collectionItem
	TotalCents int64
	Remittance string
	FeeYear    int
}

func numericToCents(n pgtype.Numeric) (int64, bool) {
	if !n.Valid {
		return 0, false
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return 0, false
	}
	return int64(math.Round(f.Float64 * 100)), true
}

func centsToFloat(c int64) float64 {
	return float64(c) / 100
}

func centsToNumeric(c int64) pgtype.Numeric {
	var n pgtype.Numeric
	n.Scan(fmt.Sprintf("%d.%02d", c/100, c%100))
	return n
}

// centralDueDate returns the club-wide due date for a fee year; the day is
// clamped to the length of the month (e.g. 31.02. -> 28./29.02.).
func centralDueDate(year int, settings *database.ClubFeeSetting) time.Time {
	month := time.Month(settings.DueMonth)
	lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	day := int(settings.DueDay)
	if day > lastDay {
		day = lastDay
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// feeDueDate determines when a member's fee for feeYear is due (backlog #5):
// an individual maturity date in the fee year overrides the club-wide due date;
// without club-wide setting the individual maturity date applies (legacy behaviour).
func feeDueDate(c database.ListFeeCandidatesRow, feeYear int, settings *database.ClubFeeSetting) (time.Time, bool) {
	if c.MaturityDate.Valid && c.MaturityDate.Time.Year() == feeYear {
		return c.MaturityDate.Time, true
	}
	if settings != nil {
		return centralDueDate(feeYear, settings), true
	}
	if c.MaturityDate.Valid {
		return c.MaturityDate.Time, true
	}
	return time.Time{}, false
}

// effectiveFeeCents returns the yearly fee of a member: the fee group amount
// (backlog #4) or, without group, the individual fee.
func effectiveFeeCents(c database.ListFeeCandidatesRow, executionDate time.Time) (int64, bool) {
	if cents, ok := numericToCents(c.GroupAmount); ok {
		return cents, true
	}
	if c.EndsAt.Valid && c.EndsAt.Time.Before(executionDate) {
		return 0, false
	}
	return numericToCents(c.FeeAmount)
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// computeDueCollections groups all due fees by payer. Members without own payer
// pay for themselves. Fees are skipped if the payer has no SEPA mandate or does
// not pay by direct debit. If selected is not empty, only fees of selected members
// (or of members whose payer is selected) are included (individual collection).
func computeDueCollections(
	candidates []database.ListFeeCandidatesRow,
	payerAccounts []database.ListSepaPayerAccountsRow,
	settings *database.ClubFeeSetting,
	executionDate time.Time,
	feeYear int,
	selected map[uuid.UUID]bool,
) []payerCollection {
	execDay := dateOnly(executionDate)
	accounts := make(map[uuid.UUID]database.ListSepaPayerAccountsRow, len(payerAccounts))
	for _, a := range payerAccounts {
		accounts[uuid.UUID(a.MemberID.Bytes)] = a
	}

	byPayer := map[uuid.UUID]*payerCollection{}
	for _, c := range candidates {
		memberID := uuid.UUID(c.MemberID.Bytes)
		payerID := memberID
		if c.FeePayerMemberID.Valid {
			payerID = uuid.UUID(c.FeePayerMemberID.Bytes)
		}
		if len(selected) > 0 && !selected[memberID] && !selected[payerID] {
			continue
		}

		cents, ok := effectiveFeeCents(c, execDay)
		if !ok || cents <= 0 {
			continue
		}
		due, ok := feeDueDate(c, feeYear, settings)
		if !ok || dateOnly(due).After(execDay) {
			continue
		}
		account, ok := accounts[payerID]
		if !ok || (account.PaymentMethod != "" && account.PaymentMethod != "sepa") {
			continue
		}

		pc, ok := byPayer[payerID]
		if !ok {
			pc = &payerCollection{Payer: account, FeeYear: feeYear}
			byPayer[payerID] = pc
		}
		pc.Items = append(pc.Items, collectionItem{MemberID: c.MemberID, FirstName: c.FirstName, LastName: c.LastName, AmountCents: cents})
		pc.TotalCents += cents
	}

	result := make([]payerCollection, 0, len(byPayer))
	for payerID, pc := range byPayer {
		sort.SliceStable(pc.Items, func(i, j int) bool {
			iPayer := uuid.UUID(pc.Items[i].MemberID.Bytes) == payerID
			jPayer := uuid.UUID(pc.Items[j].MemberID.Bytes) == payerID
			if iPayer != jPayer {
				return iPayer
			}
			return fullName(pc.Items[i].LastName, pc.Items[i].FirstName) < fullName(pc.Items[j].LastName, pc.Items[j].FirstName)
		})
		pc.Remittance = remittanceText(feeYear, payerID, pc.Items)
		result = append(result, *pc)
	}
	sort.Slice(result, func(i, j int) bool {
		return fullName(result[i].Payer.LastName, result[i].Payer.FirstName) < fullName(result[j].Payer.LastName, result[j].Payer.FirstName)
	})
	return result
}

func fullName(parts ...string) string {
	return strings.ToLower(strings.Join(parts, " "))
}

// remittanceText lists the names of all members whose fees are included, if the
// transaction is not only the payer's own fee. The SEPA generator limits it to 140 characters.
func remittanceText(feeYear int, payerID uuid.UUID, items []collectionItem) string {
	text := fmt.Sprintf("Mitgliedsbeitrag %d", feeYear)
	if len(items) == 1 && uuid.UUID(items[0].MemberID.Bytes) == payerID {
		return text
	}
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.FirstName + " " + it.LastName
	}
	return text + ": " + strings.Join(names, ", ")
}

// loadDueCollections reads all data needed to determine the due SEPA collections.
func (s *Server) loadDueCollections(ctx context.Context, q *database.Queries, clubID uuid.UUID, executionDate time.Time, feeYear int, selected map[uuid.UUID]bool) ([]payerCollection, error) {
	candidates, err := q.ListFeeCandidates(ctx, database.ListFeeCandidatesParams{
		ClubID:        uuidToPgtype(clubID),
		ReferenceDate: pgtype.Date{Time: executionDate, Valid: true},
		FeeYear:       int32(feeYear),
	})
	if err != nil {
		return nil, err
	}
	accounts, err := q.ListSepaPayerAccounts(ctx, uuidToPgtype(clubID))
	if err != nil {
		return nil, err
	}
	var settings *database.ClubFeeSetting
	if st, err := q.GetClubFeeSettings(ctx, uuidToPgtype(clubID)); err == nil {
		settings = &st
	} else if !isNoRows(err) {
		return nil, err
	}
	return computeDueCollections(candidates, accounts, settings, executionDate, feeYear, selected), nil
}
