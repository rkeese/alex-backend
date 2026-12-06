package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rkeese/alex-backend/internal/database"
	"github.com/rkeese/alex-backend/internal/sepa"
)

// --- SEPA ---

type SEPAIncludedMember struct {
	MemberID  string  `json:"member_id"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	Amount    float64 `json:"amount"`
}

// SEPAMemberResponse is one direct debit transaction (per payer).
type SEPAMemberResponse struct {
	MemberID            string               `json:"member_id"`
	FirstName           string               `json:"first_name"`
	LastName            string               `json:"last_name"`
	Amount              float64              `json:"amount"`
	FeeLabel            string               `json:"fee_label"`
	RemittanceInfo      string               `json:"remittance_info"`
	FeeYear             int                  `json:"fee_year"`
	IncludedMembers     []SEPAIncludedMember `json:"included_members"`
	MemberIBAN          string               `json:"member_iban"`
	MemberBIC           string               `json:"member_bic,omitempty"`
	MandateReference    string               `json:"mandate_reference"`
	MandateIssuedAt     string               `json:"mandate_issued_at"`
	SequenceType        string               `json:"sequence_type"`
	TargetAccountHolder string               `json:"target_account_holder"`
	TargetIBAN          string               `json:"target_iban"`
	TargetBankName      string               `json:"target_bank_name"`
}

func toSEPAMemberResponse(pc payerCollection) SEPAMemberResponse {
	p := pc.Payer
	resp := SEPAMemberResponse{
		MemberID:            uuidToString(p.MemberID),
		FirstName:           p.FirstName,
		LastName:            p.LastName,
		Amount:              centsToFloat(pc.TotalCents),
		FeeLabel:            pc.Remittance,
		RemittanceInfo:      pc.Remittance,
		FeeYear:             pc.FeeYear,
		IncludedMembers:     make([]SEPAIncludedMember, 0, len(pc.Items)),
		MemberIBAN:          p.Iban,
		MemberBIC:           p.Bic.String,
		MandateReference:    p.MandateReference.String,
		SequenceType:        p.NextDirectDebitType,
		TargetAccountHolder: p.TargetAccountHolder,
		TargetIBAN:          p.TargetIban,
		TargetBankName:      p.TargetBankName,
	}
	if p.MandateIssuedAt.Valid {
		resp.MandateIssuedAt = p.MandateIssuedAt.Time.Format("2006-01-02")
	}
	for _, it := range pc.Items {
		resp.IncludedMembers = append(resp.IncludedMembers, SEPAIncludedMember{
			MemberID:  uuidToString(it.MemberID),
			FirstName: it.FirstName,
			LastName:  it.LastName,
			Amount:    centsToFloat(it.AmountCents),
		})
	}
	return resp
}

// parseCollectionScope parses execution date, optional fee year (default: year of
// the execution date) and optional member selection.
func parseCollectionScope(executionDateStr string, feeYear *int, memberIDs []string) (time.Time, int, map[uuid.UUID]bool, []FieldError) {
	var errs []FieldError
	executionDate, err := time.Parse("2006-01-02", executionDateStr)
	if err != nil {
		errs = append(errs, FieldError{Field: "execution_date", Message: "Bitte ein gültiges Ausführungsdatum angeben (JJJJ-MM-TT)."})
	}
	year := executionDate.Year()
	if feeYear != nil {
		if *feeYear < 2000 || *feeYear > 2100 {
			errs = append(errs, FieldError{Field: "fee_year", Message: "Ungültiges Beitragsjahr."})
		}
		year = *feeYear
	}
	selected := map[uuid.UUID]bool{}
	for _, idStr := range memberIDs {
		idStr = strings.TrimSpace(idStr)
		if idStr == "" {
			continue
		}
		id, err := uuid.Parse(idStr)
		if err != nil {
			errs = append(errs, FieldError{Field: "member_ids", Message: fmt.Sprintf("Ungültige Mitglieds-ID: %s", idStr)})
			continue
		}
		selected[id] = true
	}
	return executionDate, year, selected, errs
}

func (s *Server) handleGetSEPAMembers(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}

	query := r.URL.Query()
	var feeYear *int
	if fy := query.Get("fee_year"); fy != "" {
		v, err := strconv.Atoi(fy)
		if err != nil {
			writeValidationErrors(w, []FieldError{{Field: "fee_year", Message: "Ungültiges Beitragsjahr."}})
			return
		}
		feeYear = &v
	}
	var memberIDs []string
	if ids := query.Get("member_ids"); ids != "" {
		memberIDs = strings.Split(ids, ",")
	}
	executionDate, year, selected, errs := parseCollectionScope(query.Get("execution_date"), feeYear, memberIDs)
	if len(errs) > 0 {
		writeValidationErrors(w, errs)
		return
	}

	collections, err := s.loadDueCollections(r.Context(), s.Queries, clubID, executionDate, year, selected)
	if err != nil {
		writeDBError(w, r, err, "load due collections")
		return
	}

	response := make([]SEPAMemberResponse, 0, len(collections))
	for _, pc := range collections {
		response = append(response, toSEPAMemberResponse(pc))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(response)
}

type GenerateSEPARequest struct {
	ExecutionDate string   `json:"execution_date"` // YYYY-MM-DD
	FeeYear       *int     `json:"fee_year"`       // optional, default: year of execution_date
	MemberIDs     []string `json:"member_ids"`     // optional: collect only these members (individual collection)
}

func (s *Server) handleGenerateSEPA(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}

	var req GenerateSEPARequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Die Anfrage enthält ungültige Daten.")
		return
	}
	executionDate, feeYear, selected, errs := parseCollectionScope(req.ExecutionDate, req.FeeYear, req.MemberIDs)
	if len(errs) > 0 {
		writeValidationErrors(w, errs)
		return
	}

	club, err := s.Queries.GetClubByID(r.Context(), uuidToPgtype(clubID))
	if err != nil {
		writeDBError(w, r, err, "get club")
		return
	}

	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeDBError(w, r, err, "start transaction")
		return
	}
	defer tx.Rollback(r.Context())
	qtx := s.Queries.WithTx(tx)

	// Serialize exports per club so that a fee year cannot be collected twice concurrently.
	if _, err := tx.Exec(r.Context(), "SELECT pg_advisory_xact_lock(hashtextextended('sepa_export:' || $1::text, 0))", clubID.String()); err != nil {
		writeDBError(w, r, err, "lock sepa export")
		return
	}

	collections, err := s.loadDueCollections(r.Context(), qtx, clubID, executionDate, feeYear, selected)
	if err != nil {
		writeDBError(w, r, err, "load due collections")
		return
	}
	if len(collections) == 0 {
		writeError(w, http.StatusNotFound, ErrCodeNotFound, "Zum gewählten Ausführungsdatum sind keine Beiträge per Lastschrift fällig.")
		return
	}

	// Since constraints were relaxed for import, mandate data must be checked before generating SEPA.
	validationErrors := []FieldError{}
	for _, pc := range collections {
		name := pc.Payer.FirstName + " " + pc.Payer.LastName
		if !pc.Payer.MandateReference.Valid || pc.Payer.MandateReference.String == "" {
			validationErrors = append(validationErrors, FieldError{Field: "mandate_reference", Message: fmt.Sprintf("Mandatsreferenz fehlt bei %s.", name)})
		}
		if !pc.Payer.MandateIssuedAt.Valid {
			validationErrors = append(validationErrors, FieldError{Field: "mandate_granted_at", Message: fmt.Sprintf("Datum der Mandatserteilung fehlt bei %s.", name)})
		}
	}
	if len(validationErrors) > 0 {
		writeAPIError(w, http.StatusBadRequest, APIError{
			Error:   "Die Lastschriftdatei kann nicht erstellt werden, da bei einigen Mitgliedern Mandatsdaten fehlen.",
			Code:    ErrCodeValidation,
			Details: validationErrors,
		})
		return
	}

	zipBytes, err := buildSEPAZip(club.Name, executionDate, collections)
	if err != nil {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, "Die Lastschriftdatei konnte nicht erstellt werden.")
		return
	}

	// Record the collection (backlog #5) so that the fee year is not collected twice.
	var totalCents int64
	for _, pc := range collections {
		totalCents += pc.TotalCents
	}
	export, err := qtx.CreateSepaExport(r.Context(), database.CreateSepaExportParams{
		ClubID:           uuidToPgtype(clubID),
		ExecutionDate:    pgtype.Date{Time: executionDate, Valid: true},
		FeeYear:          int32(feeYear),
		TransactionCount: int32(len(collections)),
		TotalAmount:      centsToNumeric(totalCents),
	})
	if err != nil {
		writeDBError(w, r, err, "create sepa export")
		return
	}
	for _, pc := range collections {
		for _, it := range pc.Items {
			if err := qtx.CreateFeeCollection(r.Context(), database.CreateFeeCollectionParams{
				ClubID:             uuidToPgtype(clubID),
				SepaExportID:       export.ID,
				MemberID:           it.MemberID,
				PayerMemberID:      pc.Payer.MemberID,
				PayerBankAccountID: pc.Payer.BankAccountID,
				FeeYear:            int32(feeYear),
				Amount:             centsToNumeric(it.AmountCents),
				SequenceType:       pc.Payer.NextDirectDebitType,
				CollectionDate:     pgtype.Date{Time: executionDate, Valid: true},
			}); err != nil {
				writeDBError(w, r, err, "create fee collection")
				return
			}
		}
		if err := qtx.MarkBankAccountCollected(r.Context(), database.MarkBankAccountCollectedParams{
			ID:         pc.Payer.BankAccountID,
			LastUsedAt: pgtype.Date{Time: executionDate, Valid: true},
		}); err != nil {
			writeDBError(w, r, err, "mark bank account collected")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeDBError(w, r, err, "commit sepa export")
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=sepa_files.zip")
	w.Header().Set("X-Sepa-Export-Id", uuidToString(export.ID))
	w.Header().Set("Access-Control-Expose-Headers", "X-Sepa-Export-Id, Content-Disposition")
	w.Write(zipBytes)
}

// buildSEPAZip creates one XML file per target club account, grouped by sequence type.
func buildSEPAZip(initiatorName string, executionDate time.Time, collections []payerCollection) ([]byte, error) {
	bankGroups := make(map[string]map[string]*sepa.PaymentGroup)
	bankNames := make(map[string]string)
	var ibanOrder []string

	for _, pc := range collections {
		p := pc.Payer
		seqType := p.NextDirectDebitType
		if seqType == "" {
			seqType = "followup"
		}
		targetIBAN := strings.ReplaceAll(p.TargetIban, " ", "")
		if _, ok := bankGroups[targetIBAN]; !ok {
			bankGroups[targetIBAN] = make(map[string]*sepa.PaymentGroup)
			bankNames[targetIBAN] = p.TargetBankName
			ibanOrder = append(ibanOrder, targetIBAN)
		}
		group, ok := bankGroups[targetIBAN][seqType]
		if !ok {
			group = &sepa.PaymentGroup{
				CreditorName: p.TargetAccountHolder,
				CreditorIBAN: targetIBAN,
				CreditorBIC:  p.TargetBic,
				CreditorID:   p.TargetCreditorID,
				SequenceType: seqType,
			}
			bankGroups[targetIBAN][seqType] = group
		}

		debtorName := strings.TrimSpace(p.AccountHolder)
		if debtorName == "" {
			debtorName = p.FirstName + " " + p.LastName
		}
		group.Transactions = append(group.Transactions, sepa.Transaction{
			EndToEndID:     uuid.New().String(),
			Amount:         centsToFloat(pc.TotalCents),
			DebtorName:     debtorName,
			DebtorIBAN:     strings.ReplaceAll(p.Iban, " ", ""),
			DebtorBIC:      p.Bic.String,
			MandateID:      p.MandateReference.String,
			MandateDate:    p.MandateIssuedAt.Time,
			RemittanceInfo: pc.Remittance,
		})
	}

	buf := new(bytes.Buffer)
	zipWriter := zip.NewWriter(buf)
	for _, iban := range ibanOrder {
		var paymentGroups []sepa.PaymentGroup
		for _, seq := range []string{"first", "followup", "last"} {
			if g, ok := bankGroups[iban][seq]; ok {
				paymentGroups = append(paymentGroups, *g)
			}
		}

		bankName := bankNames[iban]
		if bankName == "" {
			bankName = "SEPA_Export"
		}
		safeBankName := bankName
		if len(safeBankName) > 10 {
			safeBankName = safeBankName[:10]
		}

		xmlBytes, err := sepa.GenerateSEPA(sepa.Config{
			MessageID:      "MSG-" + time.Now().Format("20060102150405") + "-" + safeBankName,
			InitiatorName:  initiatorName,
			CollectionDate: executionDate,
		}, paymentGroups)
		if err != nil {
			return nil, err
		}
		f, err := zipWriter.Create(fmt.Sprintf("%s_%s.xml", bankName, executionDate.Format("2006-01-02")))
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(xmlBytes); err != nil {
			return nil, err
		}
	}
	if err := zipWriter.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// --- SEPA exports & collection history ---

type SepaExportResponse struct {
	ID               string  `json:"id"`
	ExecutionDate    string  `json:"execution_date"`
	FeeYear          int32   `json:"fee_year"`
	TransactionCount int32   `json:"transaction_count"`
	TotalAmount      float64 `json:"total_amount"`
	CreatedAt        string  `json:"created_at"`
}

func (s *Server) handleListSepaExports(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	exports, err := s.Queries.ListSepaExports(r.Context(), uuidToPgtype(clubID))
	if err != nil {
		writeDBError(w, r, err, "list sepa exports")
		return
	}
	response := make([]SepaExportResponse, 0, len(exports))
	for _, e := range exports {
		total, _ := numericToCents(e.TotalAmount)
		response = append(response, SepaExportResponse{
			ID:               uuidToString(e.ID),
			ExecutionDate:    e.ExecutionDate.Time.Format("2006-01-02"),
			FeeYear:          e.FeeYear,
			TransactionCount: e.TransactionCount,
			TotalAmount:      centsToFloat(total),
			CreatedAt:        timestampToString(e.CreatedAt),
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(response)
}

// handleDeleteSepaExport cancels an export: its fees count as not collected again.
func (s *Server) handleDeleteSepaExport(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	exportID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Ungültige Export-ID.")
		return
	}

	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeDBError(w, r, err, "start transaction")
		return
	}
	defer tx.Rollback(r.Context())
	qtx := s.Queries.WithTx(tx)

	if _, err := qtx.GetSepaExport(r.Context(), database.GetSepaExportParams{ID: uuidToPgtype(exportID), ClubID: uuidToPgtype(clubID)}); err != nil {
		if isNoRows(err) {
			writeError(w, http.StatusNotFound, ErrCodeNotFound, "Der Lastschrift-Export wurde nicht gefunden.")
			return
		}
		writeDBError(w, r, err, "get sepa export")
		return
	}
	if err := qtx.ResetBankAccountsOfExport(r.Context(), uuidToPgtype(exportID)); err != nil {
		writeDBError(w, r, err, "reset bank accounts")
		return
	}
	if err := qtx.DeleteSepaExport(r.Context(), database.DeleteSepaExportParams{ID: uuidToPgtype(exportID), ClubID: uuidToPgtype(clubID)}); err != nil {
		writeDBError(w, r, err, "delete sepa export")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeDBError(w, r, err, "commit")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type FeeCollectionResponse struct {
	ID             string  `json:"id"`
	SepaExportID   string  `json:"sepa_export_id"`
	MemberID       string  `json:"member_id"`
	MemberNumber   string  `json:"member_number"`
	FirstName      string  `json:"first_name"`
	LastName       string  `json:"last_name"`
	PayerMemberID  string  `json:"payer_member_id"`
	PayerName      string  `json:"payer_name"`
	FeeYear        int32   `json:"fee_year"`
	Amount         float64 `json:"amount"`
	SequenceType   string  `json:"sequence_type"`
	CollectionDate string  `json:"collection_date"`
}

func (s *Server) handleListFeeCollections(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	feeYear := time.Now().Year()
	if fy := r.URL.Query().Get("fee_year"); fy != "" {
		v, err := strconv.Atoi(fy)
		if err != nil {
			writeValidationErrors(w, []FieldError{{Field: "fee_year", Message: "Ungültiges Beitragsjahr."}})
			return
		}
		feeYear = v
	}
	rows, err := s.Queries.ListFeeCollections(r.Context(), database.ListFeeCollectionsParams{
		ClubID:  uuidToPgtype(clubID),
		FeeYear: int32(feeYear),
	})
	if err != nil {
		writeDBError(w, r, err, "list fee collections")
		return
	}
	response := make([]FeeCollectionResponse, 0, len(rows))
	for _, c := range rows {
		amount, _ := numericToCents(c.Amount)
		response = append(response, FeeCollectionResponse{
			ID:             uuidToString(c.ID),
			SepaExportID:   uuidToString(c.SepaExportID),
			MemberID:       uuidToString(c.MemberID),
			MemberNumber:   c.MemberNumber,
			FirstName:      c.FirstName,
			LastName:       c.LastName,
			PayerMemberID:  uuidToString(c.PayerMemberID),
			PayerName:      strings.TrimSpace(c.PayerFirstName + " " + c.PayerLastName),
			FeeYear:        c.FeeYear,
			Amount:         centsToFloat(amount),
			SequenceType:   c.SequenceType,
			CollectionDate: c.CollectionDate.Time.Format("2006-01-02"),
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(response)
}

// handleDeleteFeeCollection marks a single fee as not collected (e.g. returned direct debit),
// so that it can be collected again individually.
func (s *Server) handleDeleteFeeCollection(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	collectionID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Ungültige ID.")
		return
	}

	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeDBError(w, r, err, "start transaction")
		return
	}
	defer tx.Rollback(r.Context())
	qtx := s.Queries.WithTx(tx)

	params := database.GetFeeCollectionParams{ID: uuidToPgtype(collectionID), ClubID: uuidToPgtype(clubID)}
	collection, err := qtx.GetFeeCollection(r.Context(), params)
	if err != nil {
		if isNoRows(err) {
			writeError(w, http.StatusNotFound, ErrCodeNotFound, "Der Beitragseinzug wurde nicht gefunden.")
			return
		}
		writeDBError(w, r, err, "get fee collection")
		return
	}
	if collection.SequenceType == "first" && collection.PayerBankAccountID.Valid {
		if err := qtx.ResetBankAccountToFirst(r.Context(), collection.PayerBankAccountID); err != nil {
			writeDBError(w, r, err, "reset bank account")
			return
		}
	}
	if err := qtx.DeleteFeeCollection(r.Context(), database.DeleteFeeCollectionParams{ID: params.ID, ClubID: params.ClubID}); err != nil {
		writeDBError(w, r, err, "delete fee collection")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeDBError(w, r, err, "commit")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Central due date (backlog #5) ---

type FeeSettingsRequest struct {
	DueMonth *int `json:"due_month"`
	DueDay   *int `json:"due_day"`
}

type FeeSettingsResponse struct {
	DueMonth *int `json:"due_month"`
	DueDay   *int `json:"due_day"`
}

func (s *Server) handleGetFeeSettings(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	response := FeeSettingsResponse{}
	settings, err := s.Queries.GetClubFeeSettings(r.Context(), uuidToPgtype(clubID))
	if err == nil {
		m, d := int(settings.DueMonth), int(settings.DueDay)
		response.DueMonth, response.DueDay = &m, &d
	} else if !isNoRows(err) {
		writeDBError(w, r, err, "get fee settings")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(response)
}

func validateFeeSettings(req FeeSettingsRequest) []FieldError {
	var errs []FieldError
	if req.DueMonth == nil || *req.DueMonth < 1 || *req.DueMonth > 12 {
		errs = append(errs, FieldError{Field: "due_month", Message: "Bitte einen Fälligkeitsmonat zwischen 1 und 12 angeben."})
		return errs
	}
	// Leap year as reference, so that 29.02. is accepted (clamped to 28.02. in other years).
	maxDay := time.Date(2024, time.Month(*req.DueMonth)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if req.DueDay == nil || *req.DueDay < 1 || *req.DueDay > maxDay {
		errs = append(errs, FieldError{Field: "due_day", Message: fmt.Sprintf("Bitte einen Fälligkeitstag zwischen 1 und %d angeben.", maxDay)})
	}
	return errs
}

func (s *Server) handleUpdateFeeSettings(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	var req FeeSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Die Anfrage enthält ungültige Daten.")
		return
	}
	if errs := validateFeeSettings(req); len(errs) > 0 {
		writeValidationErrors(w, errs)
		return
	}
	settings, err := s.Queries.UpsertClubFeeSettings(r.Context(), database.UpsertClubFeeSettingsParams{
		ClubID:   uuidToPgtype(clubID),
		DueMonth: int16(*req.DueMonth),
		DueDay:   int16(*req.DueDay),
	})
	if err != nil {
		writeDBError(w, r, err, "update fee settings")
		return
	}
	m, d := int(settings.DueMonth), int(settings.DueDay)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(FeeSettingsResponse{DueMonth: &m, DueDay: &d})
}

func (s *Server) handleDeleteFeeSettings(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	if err := s.Queries.DeleteClubFeeSettings(r.Context(), uuidToPgtype(clubID)); err != nil {
		writeDBError(w, r, err, "delete fee settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
