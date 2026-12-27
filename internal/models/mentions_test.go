//go:build !prod

package models

import (
	"path/filepath"
	"slices"
	"testing"

	"fcc-drs/internal/db"
)

func TestSyncMentions(t *testing.T) {
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "mentions.db"))
	d, err := db.Init()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	exec := func(query string) {
		t.Helper()
		if _, err := d.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
		INSERT INTO users (id, username) VALUES (1, 'author'), (2, 'editor');
		INSERT INTO dataset_requests (id, title, requester_name) VALUES
			(1, 'one', 'A'), (2, 'two', 'A'), (3, 'three', 'A'),
			(4, 'four', 'A'), (5, 'five', 'A'), (6, 'six', 'A');
		INSERT INTO request_relations (from_id, to_id, type) VALUES
			(1, 2, 'related'), (2, 1, 'mentions');
		UPDATE dataset_requests SET description = 'DRS-2, drs3 and DRS 4',
			notes = 'DRS#3, DRS-1, DRS-99' WHERE id = 1;
		INSERT INTO request_activity (request_id, type, body) VALUES
			(1, 'comment', 'DRS-4'), (1, 'internal_note', 'DRS-5'),
			(1, 'status_changed', 'DRS-6'), (2, 'comment', 'DRS-6');
	`)

	store := NewRelationStore(d.DB, d.DriverName())
	sync := func(editor int, want ...int) int {
		t.Helper()
		if err := store.SyncMentions(1, editor); err != nil {
			t.Fatal(err)
		}
		relations, err := store.GetByRequestID(1)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		var retained int
		var related, incoming bool
		for _, rel := range relations {
			switch {
			case rel.IsFrom && rel.Type == RelationMentions:
				got = append(got, rel.ToID)
				if rel.ToID == 3 {
					retained = rel.ID
					if rel.CreatedBy != 1 {
						t.Errorf("retained mention attributed to user %d", rel.CreatedBy)
					}
				}
			case rel.IsFrom && rel.Type == RelationRelated && rel.ToID == 2:
				related = true
			case !rel.IsFrom && rel.Type == RelationMentions && rel.FromID == 2:
				incoming = true
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) || !related || !incoming {
			t.Errorf("mentions %v, want %v, related=%t, incoming=%t", got, want, related, incoming)
		}
		return retained
	}

	id := sync(1, 2, 3, 4, 5)
	exec("UPDATE dataset_requests SET description = '', notes = 'DRS-3, DRS-6' WHERE id = 1")
	if sync(2, 3, 4, 5, 6) != id {
		t.Error("recreated an unchanged mention")
	}
	exec("UPDATE dataset_requests SET notes = '' WHERE id = 1")
	sync(2, 4, 5)
	exec("UPDATE request_activity SET body = 'drs2' WHERE request_id = 1 AND type = 'comment'")
	sync(2, 2, 5)
	exec("DELETE FROM request_activity WHERE request_id = 1")
	sync(2)
}
