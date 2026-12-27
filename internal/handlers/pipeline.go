package handlers

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"fcc-drs/internal/middleware"
	"fcc-drs/internal/models"
)

func (h *Handler) CoordinatorView(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/requests", http.StatusMovedPermanently)
}

func (h *Handler) AddComment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", 400)
		return
	}

	body := strings.TrimSpace(r.FormValue("body"))
	if body == "" {
		http.Error(w, "comment body required", 400)
		return
	}

	user := middleware.GetUser(r)
	userID := 0
	if user != nil {
		userID = user.ID
	}

	evType := models.UpdateComment
	if user.IsCoordinator() && r.FormValue("internal") == "1" {
		evType = models.UpdateInternalNote
	}

	if err := h.updates.Add(id, userID, evType, body); err != nil {
		slog.Error("add comment", "error", err)
		http.Error(w, "Internal Server Error", 500)
		return
	}
	h.syncMentions(id, userID)

	req, _ := h.requests.GetByID(id)
	h.notifier.OnActivity(req, &models.Update{RequestID: id, UserID: userID, Type: evType, Body: body})
	stages, _ := h.updates.GetByRequestID(id)
	h.renderPartial(w, r, "activity", PageData{Request: req, Updates: stages})
}

func (h *Handler) GetComment(w http.ResponseWriter, r *http.Request) {
	commentID, err := strconv.Atoi(r.PathValue("comment_id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	comment, err := h.updates.GetByID(commentID)
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	h.renderPartial(w, r, "comment_view", PageData{Comment: comment})
}

func (h *Handler) EditCommentForm(w http.ResponseWriter, r *http.Request) {
	commentID, err := strconv.Atoi(r.PathValue("comment_id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	comment, err := h.updates.GetByID(commentID)
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	user := middleware.GetUser(r)
	if user == nil || (!user.IsCoordinator() && comment.UserID != user.ID) {
		http.Error(w, "Forbidden", 403)
		return
	}
	h.renderPartial(w, r, "comment_edit", PageData{Comment: comment})
}

func (h *Handler) PatchComment(w http.ResponseWriter, r *http.Request) {
	commentID, err := strconv.Atoi(r.PathValue("comment_id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	comment, err := h.updates.GetByID(commentID)
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	user := middleware.GetUser(r)
	if user == nil || (!user.IsCoordinator() && comment.UserID != user.ID) {
		http.Error(w, "Forbidden", 403)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", 400)
		return
	}
	body := strings.TrimSpace(r.FormValue("body"))
	if body == "" {
		http.Error(w, "comment body required", 400)
		return
	}
	evType := comment.Type
	if user.IsCoordinator() {
		evType = models.UpdateComment
		if r.FormValue("internal") == "1" {
			evType = models.UpdateInternalNote
		}
	}
	if err := h.updates.UpdateBody(commentID, body, evType); err != nil {
		slog.Error("patch comment", "error", err)
		http.Error(w, "Internal Server Error", 500)
		return
	}
	h.syncMentions(comment.RequestID, user.ID)
	comment.Body = body
	comment.Type = evType
	h.renderPartial(w, r, "comment_view", PageData{Comment: comment})
}

func (h *Handler) DeleteComment(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	commentID, err := strconv.Atoi(r.PathValue("comment_id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	comment, err := h.updates.GetByID(commentID)
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	user := middleware.GetUser(r)
	if user == nil || (!user.IsCoordinator() && comment.UserID != user.ID) {
		http.Error(w, "Forbidden", 403)
		return
	}
	if err := h.updates.DeleteByID(commentID); err != nil {
		slog.Error("delete comment", "error", err)
		http.Error(w, "Internal Server Error", 500)
		return
	}
	h.syncMentions(comment.RequestID, user.ID)
	req, _ := h.requests.GetByID(id)
	stages, _ := h.updates.GetByRequestID(id)
	h.renderPartial(w, r, "activity", PageData{Request: req, Updates: stages})
}

func (h *Handler) GetActivity(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	req, err := h.requests.GetByID(id)
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	updates, _ := h.updates.GetByRequestID(id)
	h.renderPartial(w, r, "activity", PageData{Request: req, Updates: updates})
}

func (h *Handler) AssignRequest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", 400)
		return
	}

	groupID, _ := strconv.Atoi(r.FormValue("assigned_group_id"))

	user := middleware.GetUser(r)
	userID := 0
	if user != nil {
		userID = user.ID
	}

	existing, _ := h.requests.GetByID(id)

	if err := h.requests.AssignGroup(id, groupID); err != nil {
		slog.Error("assign group", "error", err)
		http.Error(w, "Internal Server Error", 500)
		return
	}

	req, err := h.requests.GetByID(id)
	if err != nil {
		http.Error(w, "Internal Server Error", 500)
		return
	}

	var eventBody string
	if groupID == 0 {
		eventBody = "Group unassigned"
	} else if existing == nil || existing.AssignedGroupID == 0 {
		eventBody = "Assigned to group: " + req.AssignedGroupName
	} else {
		eventBody = existing.AssignedGroupName + " → " + req.AssignedGroupName
	}
	h.updates.Add(id, userID, models.UpdateAssigned, eventBody)
	h.notifier.OnActivity(req, &models.Update{RequestID: id, UserID: userID, Type: models.UpdateAssigned, Body: eventBody})

	groups, _ := h.groups.GetAll()
	assignedGroup := assignedGroupFrom(req, groups)
	w.Header().Set("HX-Trigger", "reload-activity")
	h.renderPartial(w, r, "assignment", PageData{
		Request:       req,
		Groups:        groups,
		AssignedGroup: assignedGroup,
	})
}

func (h *Handler) AssignCampaign(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", 400)
		return
	}

	existing, err := h.requests.GetByID(id)
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	if !campaignAssignable(existing.Status) {
		http.Error(w, "request must be approved before it can be added to a campaign", http.StatusBadRequest)
		return
	}
	if existing.PhysicsApproval != "approved" || existing.ResourcesApproval != "approved" {
		slog.Warn("campaign assignment with incomplete approval tracks",
			"request_id", id, "status", existing.Status,
			"physics_approval", existing.PhysicsApproval, "resources_approval", existing.ResourcesApproval)
	}

	campaignID, _ := strconv.Atoi(r.FormValue("campaign_id"))

	if campaignID != existing.CampaignID {
		// Closed campaigns are a historical record — locked against both
		// removal and reassignment once closed. Still-open campaigns stay
		// fully mutable.
		if existing.CampaignID != 0 && existing.CampaignStatus == "closed" {
			http.Error(w, "cannot change campaign assignment once its campaign is closed", http.StatusBadRequest)
			return
		}
		if campaignID != 0 {
			target, err := h.campaigns.GetByID(campaignID)
			if err != nil {
				http.Error(w, "Not Found", 404)
				return
			}
			if target.Status == "closed" {
				http.Error(w, "cannot assign a request to a closed campaign", http.StatusBadRequest)
				return
			}
		}
	}

	user := middleware.GetUser(r)
	userID := 0
	if user != nil {
		userID = user.ID
	}

	if err := h.requests.AssignCampaign(id, campaignID); err != nil {
		slog.Error("assign campaign", "error", err)
		http.Error(w, "Internal Server Error", 500)
		return
	}

	req, err := h.requests.GetByID(id)
	if err != nil {
		http.Error(w, "Internal Server Error", 500)
		return
	}

	var eventBody string
	if campaignID == 0 {
		eventBody = "Removed from campaign"
	} else if existing.CampaignID == 0 {
		eventBody = "Added to campaign: " + req.CampaignName
	} else {
		eventBody = existing.CampaignName + " → " + req.CampaignName
	}
	h.updates.Add(id, userID, models.UpdateCampaignAssigned, eventBody)
	h.notifier.OnActivity(req, &models.Update{RequestID: id, UserID: userID, Type: models.UpdateCampaignAssigned, Body: eventBody})

	// Being added to a campaign moves the request from approved into active work.
	if campaignID != 0 && req.Status == models.StatusApproved {
		autoBody := "approved → in progress (assigned to campaign)"
		if err := h.requests.UpdateStatus(id, models.StatusInProgress); err == nil {
			h.updates.Add(id, userID, models.UpdateStatusChanged, autoBody)
			if fresh, err := h.requests.GetByID(id); err == nil {
				req = fresh
				h.notifier.OnActivity(req, &models.Update{RequestID: id, UserID: userID, Type: models.UpdateStatusChanged, Body: autoBody})
			}
		}
	}

	updates, _ := h.updates.GetByRequestID(id)
	groups, _ := h.groups.GetAll()
	assignedGroup := assignedGroupFrom(req, groups)
	campaigns, _ := h.campaigns.GetAssignable(req.CampaignID)
	relations, _ := h.relations.GetByRequestID(id)
	cards, _ := h.generatorCards.GetByRequestID(id)
	transIDs, _ := h.transformationIDs.GetByRequestID(id)
	h.renderPartial(w, r, "request_detail", PageData{
		Request:           req,
		Updates:           updates,
		Groups:            groups,
		AssignedGroup:     assignedGroup,
		Campaigns:         campaigns,
		Relations:         relations,
		GeneratorCards:    cards,
		TransformationIDs: transIDs,
	})
}

func (h *Handler) UpdatePriority(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Not Found", 404)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", 400)
		return
	}

	existing, err := h.requests.GetByID(id)
	if err != nil {
		http.Error(w, "Internal Server Error", 500)
		return
	}

	priority := models.Priority(r.FormValue("priority"))
	if err := h.requests.UpdatePriority(id, priority); err != nil {
		slog.Error("update priority", "error", err)
		http.Error(w, "Internal Server Error", 500)
		return
	}

	user := middleware.GetUser(r)
	userID := 0
	if user != nil {
		userID = user.ID
	}
	body := string(existing.Priority) + " → " + string(priority)
	h.updates.Add(id, userID, models.UpdatePriorityChanged, body)

	req, err := h.requests.GetByID(id)
	if err != nil {
		http.Error(w, "Internal Server Error", 500)
		return
	}
	h.notifier.OnActivity(req, &models.Update{RequestID: id, UserID: userID, Type: models.UpdatePriorityChanged, Body: body})

	htmxTarget := r.Header.Get("HX-Target")
	if strings.HasPrefix(htmxTarget, "row-") && strings.HasSuffix(htmxTarget, "-desktop") {
		h.renderPartial(w, r, "request_row", PageData{Request: req})
		return
	}
	if strings.HasPrefix(htmxTarget, "row-") {
		h.renderPartial(w, r, "request_card", PageData{Request: req})
		return
	}
	updates, _ := h.updates.GetByRequestID(id)
	groups, _ := h.groups.GetAll()
	assignedGroup := assignedGroupFrom(req, groups)
	campaigns, _ := h.campaigns.GetAssignable(req.CampaignID)
	relations, _ := h.relations.GetByRequestID(id)
	cards, _ := h.generatorCards.GetByRequestID(id)
	transIDs, _ := h.transformationIDs.GetByRequestID(id)
	h.renderPartial(w, r, "request_detail", PageData{
		Request:           req,
		Updates:           updates,
		Groups:            groups,
		AssignedGroup:     assignedGroup,
		Campaigns:         campaigns,
		Relations:         relations,
		GeneratorCards:    cards,
		TransformationIDs: transIDs,
	})
}

func (h *Handler) BatchAction(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", 400)
		return
	}

	action := r.FormValue("action")
	ids := r.Form["ids"]

	var status models.Status
	switch action {
	case "approve":
		status = models.StatusApproved
	case "in_progress":
		status = models.StatusInProgress
	case "complete":
		status = models.StatusCompleted
	case "reject":
		status = models.StatusRejected
	default:
		http.Error(w, "unknown action", 400)
		return
	}

	user := middleware.GetUser(r)
	userID := 0
	userName := ""
	if user != nil {
		userID = user.ID
		userName = user.DisplayName
	}

	for _, idStr := range ids {
		id, err := strconv.Atoi(idStr)
		if err != nil {
			continue
		}
		existing, err := h.requests.GetByID(id)
		if err != nil {
			continue
		}
		if err := h.requests.UpdateStatus(id, status); err != nil {
			slog.Error("batch update status", "id", id, "error", err)
			continue
		}
		body := strings.ToLower(models.StatusLabel(existing.Status)) + " → " + strings.ToLower(models.StatusLabel(status))
		if userName != "" {
			body += " (by " + userName + ")"
		}
		h.updates.Add(id, userID, models.UpdateStatusChanged, body)
		if fresh, err := h.requests.GetByID(id); err == nil {
			h.notifier.OnActivity(fresh, &models.Update{RequestID: id, UserID: userID, Type: models.UpdateStatusChanged, Body: body})
		}
	}

	w.Header().Set("HX-Redirect", r.Header.Get("HX-Current-URL"))
	if w.Header().Get("HX-Redirect") == "" {
		w.Header().Set("HX-Redirect", "/requests")
	}
	w.WriteHeader(http.StatusOK)
}
