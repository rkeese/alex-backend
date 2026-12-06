package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rkeese/alex-backend/internal/database"
)

type FeeGroupRequest struct {
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Amount      *float64 `json:"amount"`
	Assignment  *string  `json:"assignment"`
	MinAge      *int     `json:"min_age"`
	MaxAge      *int     `json:"max_age"`
	IsActive    *bool    `json:"is_active"`
	SortOrder   *int     `json:"sort_order"`
}

type FeeGroupResponse struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Amount      float64 `json:"amount"`
	Assignment  string  `json:"assignment"`
	MinAge      *int32  `json:"min_age"`
	MaxAge      *int32  `json:"max_age"`
	IsActive    bool    `json:"is_active"`
	SortOrder   int32   `json:"sort_order"`
}

func toFeeGroupResponse(g database.FeeGroup) FeeGroupResponse {
	amount, _ := numericToCents(g.Amount)
	resp := FeeGroupResponse{
		ID:          uuidToString(g.ID),
		Name:        g.Name,
		Description: textToString(g.Description),
		Amount:      centsToFloat(amount),
		Assignment:  g.Assignment,
		IsActive:    g.IsActive,
		SortOrder:   g.SortOrder,
	}
	if g.MinAge.Valid {
		resp.MinAge = &g.MinAge.Int32
	}
	if g.MaxAge.Valid {
		resp.MaxAge = &g.MaxAge.Int32
	}
	return resp
}

func intToPgInt4(v *int) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(*v), Valid: true}
}

func validateFeeGroupRequest(req *FeeGroupRequest) []FieldError {
	req.Name = strings.TrimSpace(req.Name)
	emptyToNil(&req.Description)
	emptyToNil(&req.Assignment)

	var errs []FieldError
	if req.Name == "" {
		errs = append(errs, FieldError{Field: "name", Message: "Bezeichnung ist ein Pflichtfeld."})
	}
	if req.Amount == nil {
		errs = append(errs, FieldError{Field: "amount", Message: "Betrag ist ein Pflichtfeld."})
	} else if *req.Amount < 0 {
		errs = append(errs, FieldError{Field: "amount", Message: "Der Betrag darf nicht negativ sein."})
	}
	if req.Assignment != nil && !containsString(allowedFeeAssignments, *req.Assignment) {
		errs = append(errs, FieldError{Field: "assignment", Message: constraintMessages["membership_fees_assignment_check"].message})
	}
	if req.MinAge != nil && *req.MinAge < 0 {
		errs = append(errs, FieldError{Field: "min_age", Message: "Das Mindestalter darf nicht negativ sein."})
	}
	if req.MaxAge != nil && *req.MaxAge < 0 {
		errs = append(errs, FieldError{Field: "max_age", Message: "Das Höchstalter darf nicht negativ sein."})
	}
	if req.MinAge != nil && req.MaxAge != nil && *req.MinAge > *req.MaxAge {
		errs = append(errs, FieldError{Field: "max_age", Message: "Das Höchstalter muss größer oder gleich dem Mindestalter sein."})
	}
	return errs
}

func (req FeeGroupRequest) values() (pgtype.Numeric, string, bool, int32) {
	amount := centsToNumeric(int64(math.Round(*req.Amount * 100)))
	assignment := "1_ideel"
	if req.Assignment != nil {
		assignment = *req.Assignment
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	var sortOrder int32
	if req.SortOrder != nil {
		sortOrder = int32(*req.SortOrder)
	}
	return amount, assignment, isActive, sortOrder
}

func (s *Server) handleListFeeGroups(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	groups, err := s.Queries.ListFeeGroups(r.Context(), uuidToPgtype(clubID))
	if err != nil {
		writeDBError(w, r, err, "list fee groups")
		return
	}
	response := make([]FeeGroupResponse, 0, len(groups))
	for _, g := range groups {
		response = append(response, toFeeGroupResponse(g))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(response)
}

func (s *Server) handleCreateFeeGroup(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	var req FeeGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Die Anfrage enthält ungültige Daten.")
		return
	}
	if errs := validateFeeGroupRequest(&req); len(errs) > 0 {
		writeValidationErrors(w, errs)
		return
	}
	amount, assignment, isActive, sortOrder := req.values()
	group, err := s.Queries.CreateFeeGroup(r.Context(), database.CreateFeeGroupParams{
		ClubID:      uuidToPgtype(clubID),
		Name:        req.Name,
		Description: stringToPgText(req.Description),
		Amount:      amount,
		Assignment:  assignment,
		MinAge:      intToPgInt4(req.MinAge),
		MaxAge:      intToPgInt4(req.MaxAge),
		IsActive:    isActive,
		SortOrder:   sortOrder,
	})
	if err != nil {
		writeDBError(w, r, err, "create fee group")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(toFeeGroupResponse(group))
}

func (s *Server) handleUpdateFeeGroup(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	groupID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Ungültige ID der Beitragsgruppe.")
		return
	}
	var req FeeGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Die Anfrage enthält ungültige Daten.")
		return
	}
	if errs := validateFeeGroupRequest(&req); len(errs) > 0 {
		writeValidationErrors(w, errs)
		return
	}
	amount, assignment, isActive, sortOrder := req.values()
	group, err := s.Queries.UpdateFeeGroup(r.Context(), database.UpdateFeeGroupParams{
		ID:          uuidToPgtype(groupID),
		ClubID:      uuidToPgtype(clubID),
		Name:        req.Name,
		Description: stringToPgText(req.Description),
		Amount:      amount,
		Assignment:  assignment,
		MinAge:      intToPgInt4(req.MinAge),
		MaxAge:      intToPgInt4(req.MaxAge),
		IsActive:    isActive,
		SortOrder:   sortOrder,
	})
	if err != nil {
		if isNoRows(err) {
			writeError(w, http.StatusNotFound, ErrCodeNotFound, "Die Beitragsgruppe wurde nicht gefunden.")
			return
		}
		writeDBError(w, r, err, "update fee group")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(toFeeGroupResponse(group))
}

func (s *Server) handleDeleteFeeGroup(w http.ResponseWriter, r *http.Request) {
	clubID, ok := r.Context().Value(clubIDKey).(uuid.UUID)
	if !ok {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, msgInternalError)
		return
	}
	groupID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeBadRequest, "Ungültige ID der Beitragsgruppe.")
		return
	}
	if _, err := s.Queries.GetFeeGroup(r.Context(), database.GetFeeGroupParams{ID: uuidToPgtype(groupID), ClubID: uuidToPgtype(clubID)}); err != nil {
		if isNoRows(err) {
			writeError(w, http.StatusNotFound, ErrCodeNotFound, "Die Beitragsgruppe wurde nicht gefunden.")
			return
		}
		writeDBError(w, r, err, "get fee group")
		return
	}
	count, err := s.Queries.CountFeeGroupMembers(r.Context(), uuidToPgtype(groupID))
	if err != nil {
		writeDBError(w, r, err, "count fee group members")
		return
	}
	if count > 0 {
		writeError(w, http.StatusConflict, ErrCodeInUse, fmt.Sprintf(
			"Die Beitragsgruppe ist noch %d Mitglied(ern) zugeordnet und kann nicht gelöscht werden. Bitte die Mitglieder zuerst einer anderen Gruppe zuordnen oder die Gruppe deaktivieren.", count))
		return
	}
	if err := s.Queries.DeleteFeeGroup(r.Context(), database.DeleteFeeGroupParams{ID: uuidToPgtype(groupID), ClubID: uuidToPgtype(clubID)}); err != nil {
		writeDBError(w, r, err, "delete fee group")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
