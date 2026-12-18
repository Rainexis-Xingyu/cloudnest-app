//go:build integration

package integration

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudenest_go/model"
	"gorm.io/gorm"
)

func TestSharedDestinationPublication(t *testing.T) {
	f := newFixture(t)
	var bob model.User
	if err := f.db.First(&bob, f.bobID).Error; err != nil {
		t.Fatal(err)
	}
	third := model.User{Username: fmt.Sprintf("third-%d", f.bobID), Password: bob.Password, Status: 1}
	if err := f.db.Create(&third).Error; err != nil {
		t.Fatal(err)
	}
	stranger := fixtureLogin(t, f, third.ID, "disposable-fixture-password")
	dest := fixtureFolder(t, f, f.alice, "incoming", 0)
	grant := func(token string, id, user int64, permission string) {
		t.Helper()
		f.json(t, "POST", fmt.Sprintf("/api/files/%d/collaborators", id), token, map[string]any{"user_id": user, "permission": permission}, 200)
	}
	grant(f.alice, dest.ID, f.bobID, "write")
	sub := fixtureFolder(t, f, f.bob, "folder", dest.ID)
	uploaded := f.uploadTo(t, f.bob, "entry.txt", []byte("bob"), dest.ID)
	original := f.upload(t, f.bob, "original.txt", []byte("four"))
	op := map[string]any{"file_ids": []int64{original.ID}, "target_parent_id": dest.ID}
	var copied struct {
		IDs []int64 `json:"new_ids"`
	}
	decode(t, f.json(t, "POST", "/api/files/copy", f.bob, op, 200), &copied)
	if len(copied.IDs) != 1 {
		t.Fatal("missing copy")
	}
	list := fmt.Sprintf("/api/files?parent_id=%d", dest.ID)
	check := func(token string, path string, ids ...int64) {
		t.Helper()
		var page filePageResponse
		decode(t, f.json(t, "GET", path, token, nil, 200), &page)
		seen := map[int64]int64{}
		for _, item := range page.Items {
			seen[item.ID] = item.UserID
		}
		for _, id := range ids {
			if seen[id] != f.bobID {
				t.Errorf("missing creator-owned entry %d in %s, visible %v", id, path, seen)
			}
		}
		if len(seen) != len(ids) {
			t.Errorf("unexpected listing: %v want %v", seen, ids)
		}
	}
	for _, token := range []string{f.alice, f.bob} {
		for _, suffix := range []string{"", "&cursor_mode=1"} {
			check(token, list+suffix, sub.ID, uploaded.ID, copied.IDs[0])
		}
	}
	path := fmt.Sprintf("/api/files/%d", uploaded.ID)
	f.json(t, "GET", list, stranger, nil, 403)
	f.json(t, "GET", path+"/download", stranger, nil, 403)
	f.json(t, "GET", fmt.Sprintf("/api/files/%d/download", original.ID), f.alice, nil, 403)
	// Moving an existing private item must not expose it implicitly.
	f.json(t, "POST", "/api/files/move", f.bob, op, 403)
	grant(f.bob, original.ID, f.aliceID, "write")
	f.json(t, "POST", "/api/files/move", f.bob, op, 200)
	for _, token := range []string{f.alice, f.bob} {
		check(token, list, sub.ID, uploaded.ID, copied.IDs[0], original.ID)
	}
	f.json(t, "PUT", fmt.Sprintf("/api/files/%d/rename", sub.ID), f.alice, map[string]string{"name": "managed"}, 200)
	quotaSetting(t, f, "16")
	content := []byte("hello")
	task := initializationResult(t, initVersionUpload(f, f.alice, uploaded.ID, "incoming-version-1", versionUploadInput(1, len(content)))).UploadID
	if q := quotaOverview(t, f, f.bob); q.UsedBytes != 11 || q.ReservedBytes != 5 {
		t.Fatal("creator reservation", q)
	}
	versionChunk(t, f, f.alice, task, content, 0, 200)
	updated := versionUploadReceipt(t, f, completeUploadRecorder(f, f.alice, task))
	if updated.UserID != f.bobID || updated.CurrentVersion != 2 {
		t.Fatal("owner or version changed")
	}
	for _, token := range []string{f.alice, f.bob} {
		for suffix, want := range map[string]string{"/download": "hello", "/versions/1/download": "bob"} {
			if got := f.json(t, "GET", path+suffix, token, nil, 200).Body.String(); got != want {
				t.Fatal("wrong version bytes")
			}
		}
	}
	if q := quotaOverview(t, f, f.alice); q.UsedBytes != 0 || q.ReservedBytes != 0 {
		t.Fatal("wrong account billed", q)
	}
	f.json(t, "POST", "/api/files/copy", f.bob, op, 507)
	f.json(t, "DELETE", path, f.alice, nil, 200)
	check(f.bob, "/api/files/recycle-bin", uploaded.ID)
	check(f.alice, "/api/files/recycle-bin")
	f.json(t, "POST", path+"/restore", f.alice, nil, 403)
	f.json(t, "POST", path+"/restore", f.bob, nil, 200)
	check(f.alice, list, sub.ID, uploaded.ID, copied.IDs[0], original.ID)
	f.json(t, "DELETE", path, f.bob, nil, 200)
	f.json(t, "DELETE", path+"/permanent", f.alice, nil, 403)
	f.json(t, "DELETE", path+"/permanent", f.bob, nil, 200)
	if q := quotaOverview(t, f, f.bob); q.UsedBytes != 8 || q.ReservedBytes != 0 {
		t.Fatal("wrong retained bytes", q)
	}
}

func TestSharedDestinationGrantRollbackAndRevocation(t *testing.T) {
	f := newFixture(t)
	dest := fixtureFolder(t, f, f.alice, "publish", 0)
	grants := func(id int64) string { return fmt.Sprintf("/api/files/%d/collaborators", id) }
	f.json(t, "POST", grants(dest.ID), f.alice, map[string]any{"user_id": f.bobID, "permission": "write"}, 200)
	const hook = "test:shared_destination_grant"
	if err := f.db.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
		if grant, ok := tx.Statement.Dest.(*model.FilePermission); ok && grant.UserID == f.aliceID {
			tx.AddError(errors.New("injected grant failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	f.json(t, "POST", "/api/files/folders", f.bob, map[string]any{"name": "new", "parent_id": dest.ID}, 500)
	f.db.Callback().Create().Remove(hook)
	var n int64
	if err := f.db.Model(&model.File{}).Where("parent_id=?", dest.ID).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("partial shared publication", n, err)
	}
	item := fixtureFolder(t, f, f.bob, "new", dest.ID)
	revoke := fmt.Sprintf("%s/%d", grants(item.ID), f.aliceID)
	f.json(t, "DELETE", revoke, f.bob, nil, 409)
	f.json(t, "POST", grants(item.ID), f.bob, map[string]any{"user_id": f.aliceID, "permission": "read"}, 409)
	f.json(t, "DELETE", fmt.Sprintf("%s/%d", grants(dest.ID), f.bobID), f.alice, nil, 200)
	f.json(t, "POST", "/api/files/folders", f.bob, map[string]any{"name": "later", "parent_id": dest.ID}, 403)
	f.json(t, "POST", "/api/files/move", f.bob, map[string]any{"file_ids": []int64{item.ID}, "target_parent_id": 0}, 200)
	f.json(t, "DELETE", revoke, f.bob, nil, 200)
	f.json(t, "GET", fmt.Sprintf("/api/files?parent_id=%d", item.ID), f.alice, nil, 403)
}

// Two different actors repeatedly move the same entry across two namespaces,
// race trash and restore, and check that neither bytes nor grants multiply.
func TestSharedDestinationConcurrentMovesAndRecycle(t *testing.T) {
	f := newFixture(t)
	var parents []int64
	for _, name := range []string{"one", "two"} {
		dir := fixtureFolder(t, f, f.alice, name, 0)
		parents = append(parents, dir.ID)
		f.json(t, "POST", fmt.Sprintf("/api/files/%d/collaborators", dir.ID), f.alice, map[string]any{"user_id": f.bobID, "permission": "write"}, 200)
	}
	item := f.uploadTo(t, f.bob, "stress.txt", []byte("data"), parents[0])
	path := fmt.Sprintf("/api/files/%d", item.ID)
	race := func(method, url string, move bool) {
		t.Helper()
		start := make(chan struct{})
		results := make(chan int, 8)
		for i := range 8 {
			go func() {
				token := f.bob
				if i%4 < 2 && !strings.HasSuffix(url, "/restore") {
					token = f.alice
				}
				var body any
				if move {
					body = map[string]any{"file_ids": []int64{item.ID}, "target_parent_id": parents[i%2]}
				}
				<-start
				results <- quotaJSON(f, method, url, token, body).Code
			}()
		}
		close(start)
		counts := map[int]int{}
		for range 8 {
			counts[<-results]++
		}
		if move {
			if counts[200] < 1 || counts[200]+counts[409] != 8 {
				t.Fatal("move race", counts)
			}
		} else if counts[200] != 1 || counts[404]+counts[409]+counts[403] != 7 {
			t.Fatal(method, url, counts)
		}
	}
	for range 4 {
		race("POST", "/api/files/move", true)
		race("DELETE", path, false)
		race("POST", path+"/restore", false)
		for _, token := range []string{f.alice, f.bob} {
			if got := f.json(t, "GET", path+"/download", token, nil, 200); got.Body.String() != "data" {
				t.Fatal("wrong data after restore")
			}
		}
		var grants int64
		if err := f.db.Model(&model.FilePermission{}).Where("file_id=? AND user_id=?", item.ID, f.aliceID).Count(&grants).Error; err != nil || grants != 1 {
			t.Fatal("access changed", grants, err)
		}
		if q := quotaOverview(t, f, f.bob); q.UsedBytes != 4 || q.ReservedBytes != 0 || q.RecycleBytes != 0 {
			t.Fatal("ledger drift", q)
		}
	}
}

func TestSharedDestinationTreeCopyPublishesOnlyNewObjects(t *testing.T) {
	f := newFixture(t)
	dest := fixtureFolder(t, f, f.alice, "incoming", 0)
	f.json(t, "POST", fmt.Sprintf("/api/files/%d/collaborators", dest.ID), f.alice, map[string]any{"user_id": f.bobID, "permission": "write"}, 200)
	tree := fixtureFolder(t, f, f.bob, "source", 0)
	private := f.uploadTo(t, f.bob, "inside.txt", []byte("bytes"), tree.ID)
	var receipt struct {
		IDs []int64 `json:"new_ids"`
	}
	decode(t, f.json(t, "POST", "/api/files/copy", f.bob, map[string]any{"file_ids": []int64{tree.ID}, "target_parent_id": dest.ID}, 200), &receipt)
	if len(receipt.IDs) != 1 {
		t.Fatal("copy missing")
	}
	f.json(t, "GET", fmt.Sprintf("/api/files/%d/download", private.ID), f.alice, nil, 403)
	f.json(t, "GET", fmt.Sprintf("/api/files?parent_id=%d", tree.ID), f.alice, nil, 403)
	var listing filePageResponse
	decode(t, f.json(t, "GET", fmt.Sprintf("/api/files?parent_id=%d", receipt.IDs[0]), f.alice, nil, 200), &listing)
	if len(listing.Items) != 1 || listing.Items[0].ID == private.ID || listing.Items[0].UserID != f.bobID {
		t.Fatal("copy descendants not published correctly")
	}
	if w := f.json(t, "GET", fmt.Sprintf("/api/files/%d/download", listing.Items[0].ID), f.alice, nil, 200); w.Body.String() != "bytes" {
		t.Fatal("wrong child bytes")
	}
}

func TestArchiveOverTreeLimitRejectsWithoutPartialOutput(t *testing.T) {
	f := newFixture(t)
	root := fixtureFolder(t, f, f.alice, "oversized", 0)
	children := make([]model.File, 10000) // 10,001 entries including the root.
	for i := range children {
		children[i] = model.File{UserID: f.aliceID, ParentID: root.ID, Filename: fmt.Sprintf("private-%05d", i), IsFolder: 1}
	}
	if err := f.db.CreateInBatches(children, 500).Error; err != nil {
		t.Fatal(err)
	}
	for _, out := range []*httptest.ResponseRecorder{archiveGet(f, root.ID), quotaJSON(f, "POST", "/api/files/batch-download", f.alice, map[string]any{"file_ids": []int64{root.ID}})} {
		if out.Code != 409 || out.Body.Len() > 1024 || !strings.HasPrefix(out.Header().Get("Content-Type"), "application/json") || strings.Contains(out.Body.String(), "private-") {
			t.Fatal("oversized archive published data or returned wrong error", out.Code, out.Body.Len())
		}
	}
}
