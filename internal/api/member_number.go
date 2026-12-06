package api

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rkeese/alex-backend/internal/database"
)

var reMemberNumber = regexp.MustCompile(`^(.*?)(\d+)$`)

// nextMemberNumber derives the next member number from the existing ones.
// The prefix (e.g. "26-021-" = club numbers at the district association) is kept,
// the trailing number is incremented with its zero padding (26-021-0042 -> 26-021-0043).
// The most frequently used prefix wins, so single odd numbers do not change the scheme.
// Returns "" if no existing number ends with digits.
func nextMemberNumber(existing []string) string {
	type group struct {
		count int
		max   uint64
		width int
	}
	groups := map[string]*group{}
	for _, n := range existing {
		m := reMemberNumber.FindStringSubmatch(strings.TrimSpace(n))
		if m == nil {
			continue
		}
		value, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil {
			continue
		}
		g, ok := groups[m[1]]
		if !ok {
			g = &group{}
			groups[m[1]] = g
		}
		g.count++
		if value > g.max || (value == g.max && len(m[2]) > g.width) {
			g.max = value
			g.width = len(m[2])
		}
	}

	bestPrefix, found := "", false
	for prefix, g := range groups {
		if !found || g.count > groups[bestPrefix].count || (g.count == groups[bestPrefix].count && prefix > bestPrefix) {
			bestPrefix, found = prefix, true
		}
	}
	if !found {
		return ""
	}
	g := groups[bestPrefix]
	return fmt.Sprintf("%s%0*d", bestPrefix, g.width, g.max+1)
}

// firstMemberNumber is the proposal for a club without numbered members.
func firstMemberNumber(clubNumber string) string {
	clubNumber = strings.TrimSpace(clubNumber)
	if clubNumber == "" {
		return "0001"
	}
	return clubNumber + "-0001"
}

// generateMemberNumber computes the next free member number for a club.
// When called inside a transaction, lockMemberNumbers must be called first.
func generateMemberNumber(ctx context.Context, q *database.Queries, clubID uuid.UUID) (string, error) {
	numbers, err := q.ListMemberNumbers(ctx, uuidToPgtype(clubID))
	if err != nil {
		return "", err
	}
	if next := nextMemberNumber(numbers); next != "" {
		return next, nil
	}
	club, err := q.GetClubByID(ctx, uuidToPgtype(clubID))
	if err != nil {
		return "", err
	}
	return firstMemberNumber(club.Number.String), nil
}

// lockMemberNumbers serializes automatic number assignment per club until the transaction ends.
func lockMemberNumbers(ctx context.Context, tx pgx.Tx, clubID uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('member_number:' || $1::text, 0))", clubID.String())
	return err
}

// searchTerms splits a free-text query into terms and escapes LIKE wildcards.
func searchTerms(q string) []string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	terms := []string{}
	for _, t := range strings.Fields(q) {
		terms = append(terms, replacer.Replace(t))
	}
	return terms
}
