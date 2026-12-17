//go:build integration

package integration

import (
	"fmt"
	"testing"
	"time"

	"cloudenest_go/model"
)

func requireStoredReceiptTime(t *testing.T, field string, received, stored time.Time) {
	t.Helper()
	if received.IsZero() || stored.IsZero() || !received.Equal(stored) {
		t.Errorf("%s receipt %s differs from stored %s", field, received, stored)
	}
}

func TestCreationReceiptsUsePersistedTimes(t *testing.T) {
	t.Run("folder", func(t *testing.T) {
		f := newFixture(t)
		var response struct{ Item model.File }
		decode(t, f.json(t, "POST", "/api/files/folders", f.alice,
			map[string]any{"name": "receipt folder", "parent_id": 0}, 200), &response)
		var stored model.File
		if err := f.db.First(&stored, response.Item.ID).Error; err != nil {
			t.Fatal(err)
		}
		requireStoredReceiptTime(t, "folder.create_time", response.Item.CreateTime, stored.CreateTime)
		requireStoredReceiptTime(t, "folder.update_time", response.Item.UpdateTime, stored.UpdateTime)
		if response.Item.CurrentVersion != stored.CurrentVersion {
			t.Errorf("folder receipt version %d differs from stored %d", response.Item.CurrentVersion, stored.CurrentVersion)
		}
	})
	t.Run("workspace", func(t *testing.T) {
		f := newFixture(t)
		var response struct{ Item model.Workspace }
		decode(t, f.json(t, "POST", "/api/workspaces", f.alice,
			map[string]string{"name": "receipt workspace"}, 200), &response)
		var stored model.Workspace
		if err := f.db.First(&stored, response.Item.ID).Error; err != nil {
			t.Fatal(err)
		}
		requireStoredReceiptTime(t, "workspace.create_time", response.Item.CreateTime, stored.CreateTime)
		if response.Item.RootFileID == nil || stored.RootFileID == nil || *response.Item.RootFileID != *stored.RootFileID {
			t.Fatal("workspace receipt lost its committed root")
		}
	})
	for _, restore := range []bool{false, true} {
		t.Run(fmt.Sprintf("version_restore=%t", restore), func(t *testing.T) {
			f := newFixture(t)
			file := f.upload(t, f.alice, "receipt target.txt", []byte("original receipt bytes"))
			source := f.upload(t, f.alice, "receipt source.txt", []byte("replacement receipt bytes"))
			var response struct{ Item model.FileVersion }
			decode(t, f.json(t, "POST", fmt.Sprintf("/api/files/%d/versions", file.ID), f.alice,
				map[string]any{"storage_id": *source.StorageID, "base_version": 1}, 200), &response)
			if restore {
				decode(t, f.json(t, "POST", fmt.Sprintf("/api/files/%d/versions/1/restore", file.ID), f.alice,
					map[string]int{"base_version": 2}, 200), &response)
			}
			var stored model.FileVersion
			if err := f.db.First(&stored, response.Item.ID).Error; err != nil {
				t.Fatal(err)
			}
			requireStoredReceiptTime(t, "version.create_time", response.Item.CreateTime, stored.CreateTime)
			var history struct{ Items []model.FileVersion }
			decode(t, f.json(t, "GET", fmt.Sprintf("/api/files/%d/versions", file.ID), f.alice, nil, 200), &history)
			if len(history.Items) == 0 || history.Items[0].ID != response.Item.ID {
				t.Fatal("new version missing from current history")
			}
			requireStoredReceiptTime(t, "history.create_time", response.Item.CreateTime, history.Items[0].CreateTime)
		})
	}
}
