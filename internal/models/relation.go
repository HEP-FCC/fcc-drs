package models

import (
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// refPattern matches request keys in free text: DRS-42, DRS42, DRS 42 or DRS#42 (case-insensitive).
// RE2 has no lookbehind, so group 1 consumes the preceding boundary; keys glued to a letter, digit,
// '-', '/', '.' or '_' (e.g. "fcc-drs-42") are not matched. Group 2 is the request ID.
var refPattern = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}\-/._])drs[-# ]?(\d+)\b`)

// refIDPattern matches a single request reference typed by a user: "DRS-42", "drs42" or "42".
var refIDPattern = regexp.MustCompile(`(?i)^(?:drs[-# ]?)?(\d+)$`)

// RefKey returns the canonical reference key for a request ID, e.g. "DRS-42".
func RefKey(id int) string {
	return "DRS-" + strconv.Itoa(id)
}

// ParseRefID parses a user-typed request reference into a request ID.
func ParseRefID(s string) (int, bool) {
	m := refIDPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	id, err := strconv.Atoi(m[1])
	return id, err == nil && id > 0
}

type RelationType string

const (
	RelationExtends   RelationType = "extends"
	RelationDependsOn RelationType = "depends_on"
	RelationVariant   RelationType = "variant"
	RelationRelated   RelationType = "related"
	RelationMentions  RelationType = "mentions"
)

// RelationTypeLabels are the types available in the manual form (not mentions — that's auto-created).
var RelationTypeLabels = []Option{
	{"extends", "Extends"},
	{"depends_on", "Depends on"},
	{"variant", "Variant of"},
	{"related", "Related to"},
}

type Relation struct {
	ID            int
	FromID        int
	ToID          int
	Type          RelationType
	CreatedBy     int
	CreatedAt     time.Time
	RelatedID     int
	RelatedTitle  string
	RelatedStatus Status
	IsFrom        bool
}

func (rel *Relation) Label() string {
	switch rel.Type {
	case RelationExtends:
		if rel.IsFrom {
			return "Extends"
		}
		return "Extended by"
	case RelationDependsOn:
		if rel.IsFrom {
			return "Depends on"
		}
		return "Dependency of"
	case RelationVariant:
		return "Variant of"
	case RelationRelated:
		return "Related to"
	case RelationMentions:
		if rel.IsFrom {
			return "Mentions"
		}
		return "Mentioned in"
	}
	return string(rel.Type)
}

func (rel *Relation) RelatedStatusLabel() string {
	return statusLabel(string(rel.RelatedStatus))
}

func statusLabel(s string) string {
	switch s {
	case "draft":
		return "Draft"
	case "pending":
		return "Under Review"
	case "approved":
		return "Approved"
	case "in_progress":
		return "In Progress"
	case "completed":
		return "Completed"
	case "rejected":
		return "Rejected"
	case "cancelled":
		return "Cancelled"
	}
	return s
}

type RelationStore struct {
	db *sql.DB
	dbHelper
}

func NewRelationStore(db *sql.DB, driver string) *RelationStore {
	return &RelationStore{db: db, dbHelper: newHelper(driver)}
}

// SyncMentions reconciles outgoing mentions with the saved request and its
// comments. A reference can occur in more than one place, so removing it
// from a single field need not remove the relation.
func (rs *RelationStore) SyncMentions(fromID, createdBy int) error {
	tx, err := rs.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Serialize refreshes of this request. SQLite uses a single connection.
	q := "SELECT COALESCE(description, ''), COALESCE(notes, '') FROM dataset_requests WHERE id = ?"
	if rs.driver == "postgres" {
		q += " FOR NO KEY UPDATE"
	}
	var description, notes string
	if err := tx.QueryRow(rs.rebind(q), fromID).Scan(&description, &notes); err != nil {
		return err
	}

	wanted := make(map[int]bool)
	collect := func(text string) {
		for _, match := range refPattern.FindAllStringSubmatch(text, -1) {
			id, err := strconv.Atoi(match[2])
			if err == nil && id > 0 && id != fromID {
				wanted[id] = true
			}
		}
	}
	collect(description)
	collect(notes)
	comments, err := tx.Query(rs.rebind(`
		SELECT body FROM request_activity WHERE request_id = ? AND type IN (?, ?)`),
		fromID, UpdateComment, UpdateInternalNote)
	if err != nil {
		return err
	}
	defer comments.Close()
	for comments.Next() {
		var body string
		if err := comments.Scan(&body); err != nil {
			return err
		}
		collect(body)
	}
	if err := comments.Err(); err != nil {
		return err
	}

	// Keep the original creator and timestamp for surviving mentions.
	existing, err := tx.Query(rs.rebind(`
		SELECT to_id FROM request_relations WHERE from_id = ? AND type = ?`), fromID, RelationMentions)
	if err != nil {
		return err
	}
	defer existing.Close()
	var stale []int
	for existing.Next() {
		var id int
		if err := existing.Scan(&id); err != nil {
			return err
		}
		if !wanted[id] {
			stale = append(stale, id)
		}
		delete(wanted, id)
	}
	if err := existing.Err(); err != nil {
		return err
	}

	for _, id := range stale {
		if _, err := tx.Exec(rs.rebind(`
			DELETE FROM request_relations WHERE from_id = ? AND to_id = ? AND type = ?`),
			fromID, id, RelationMentions); err != nil {
			return err
		}
	}
	for id := range wanted {
		// Ignore references to requests that do not exist.
		if _, err := tx.Exec(rs.rebind(`
			INSERT INTO request_relations (from_id, to_id, type, created_by)
			SELECT ?, id, ?, NULLIF(?, 0) FROM dataset_requests WHERE id = CAST(? AS BIGINT)`),
			fromID, RelationMentions, createdBy, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (rs *RelationStore) Add(fromID, toID, createdBy int, relType RelationType) error {
	_, err := rs.db.Exec(
		rs.rebind(`INSERT INTO request_relations (from_id, to_id, type, created_by) VALUES (?, ?, ?, ?)`),
		fromID, toID, relType, createdBy,
	)
	return err
}

func (rs *RelationStore) Remove(id int) error {
	_, err := rs.db.Exec(rs.rebind(`DELETE FROM request_relations WHERE id = ?`), id)
	return err
}

func (rs *RelationStore) GetByID(id int) (*Relation, error) {
	var rel Relation
	err := rs.db.QueryRow(
		rs.rebind(`SELECT id, from_id, to_id, type, COALESCE(created_by, 0) FROM request_relations WHERE id = ?`),
		id,
	).Scan(&rel.ID, &rel.FromID, &rel.ToID, &rel.Type, &rel.CreatedBy)
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

func (rs *RelationStore) GetByRequestID(requestID int) ([]*Relation, error) {
	q := rs.rebind(`
		SELECT r.id, r.from_id, r.to_id, r.type, COALESCE(r.created_by, 0), r.created_at,
		       CASE WHEN r.from_id = ? THEN r.to_id ELSE r.from_id END,
		       dr.title, dr.status
		FROM request_relations r
		JOIN dataset_requests dr ON dr.id = CASE WHEN r.from_id = ? THEN r.to_id ELSE r.from_id END
		WHERE r.from_id = ? OR r.to_id = ?
		ORDER BY r.created_at ASC`)
	rows, err := rs.db.Query(q, requestID, requestID, requestID, requestID)
	if err != nil {
		return nil, fmt.Errorf("query relations: %w", err)
	}
	defer rows.Close()

	var relations []*Relation
	for rows.Next() {
		var rel Relation
		if err := rows.Scan(
			&rel.ID, &rel.FromID, &rel.ToID, &rel.Type, &rel.CreatedBy,
			timeVal{&rel.CreatedAt},
			&rel.RelatedID, &rel.RelatedTitle, &rel.RelatedStatus,
		); err != nil {
			return nil, err
		}
		rel.IsFrom = rel.FromID == requestID
		relations = append(relations, &rel)
	}
	return relations, rows.Err()
}
