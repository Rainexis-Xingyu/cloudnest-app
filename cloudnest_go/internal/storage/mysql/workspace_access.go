package mysql

import (
	"errors"
	"fmt"

	"cloudenest_go/internal/service/contract"
	"cloudenest_go/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var workspaceReadRoles = []string{"admin", "editor", "viewer", "member"}
var workspaceWriteRoles = []string{"admin", "editor"}

// Legacy workspaces have no root and retain their original file ACLs.
func fileAccessScope(db *gorm.DB, alias string, uid int64, write bool) *gorm.DB {
	roles, permissions := workspaceReadRoles, []string{"read", "write"}
	if write {
		roles, permissions = workspaceWriteRoles, []string{"write"}
	}
	return db.Where(fmt.Sprintf(`(
		EXISTS (SELECT 1 FROM workspace w WHERE w.id=%[1]s.workspace_id AND w.root_file_id IS NOT NULL
			AND (w.owner_id=? OR EXISTS (SELECT 1 FROM workspace_user wm WHERE wm.workspace_id=w.id AND wm.user_id=? AND wm.role IN ?)))
		OR (NOT EXISTS (SELECT 1 FROM workspace w WHERE w.id=%[1]s.workspace_id AND w.root_file_id IS NOT NULL)
			AND (%[1]s.user_id=? OR EXISTS (SELECT 1 FROM file_permission p WHERE p.file_id=%[1]s.id AND p.user_id=? AND p.permission IN ?)))
	)`, alias), uid, uid, roles, uid, uid, permissions)
}

func fileWorkspace(tx *gorm.DB, file model.File) (model.Workspace, error) {
	var ws model.Workspace
	if file.WorkspaceID == nil {
		return ws, nil
	}
	err := tx.First(&ws, "id=? AND root_file_id IS NOT NULL", *file.WorkspaceID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ws, nil
	}
	return ws, err
}

func requireWorkspaceRole(tx *gorm.DB, uid int64, ws model.Workspace, write bool) error {
	if ws.OwnerID == uid {
		return nil
	}
	roles := workspaceReadRoles
	if write {
		roles = workspaceWriteRoles
	}
	var member model.WorkspaceUser
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		First(&member, "workspace_id=? AND user_id=? AND role IN ?", ws.ID, uid, roles).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return contract.ErrForbidden
	}
	return err
}

// The parent row is locked for the duration of publication. Managed roots
// use membership only. Personal folders use explicit object grants.
type fileDestination struct {
	model.Workspace
	folderOwner int64
}

func lockedDestination(tx *gorm.DB, parentID int64) (fileDestination, error) {
	if parentID == 0 {
		return fileDestination{}, nil
	}
	var parent model.File
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&parent, parentID).Error; err != nil {
		return fileDestination{}, err
	}
	ws, err := fileWorkspace(tx, parent)
	return fileDestination{Workspace: ws, folderOwner: parent.UserID}, err
}

// Only new objects get grants. Never transfer ownership or silently publish
// the history of an existing file by moving or restoring it.
func (dest fileDestination) publish(tx *gorm.DB, entry *model.File) error {
	if dest.ID != 0 {
		entry.WorkspaceID = &dest.ID
	}
	if err := tx.Create(entry).Error; err != nil {
		return err
	}
	if dest.ID != 0 || dest.folderOwner == 0 || dest.folderOwner == entry.UserID {
		return nil
	}
	grant := model.FilePermission{FileID: entry.ID, UserID: dest.folderOwner, Permission: "write"}
	if err := tx.Create(&grant).Error; err != nil {
		return err
	}
	return writeFileAudit(tx, entry.UserID, &entry.ID, "file_permission_upsert", fmt.Sprintf("target_user=%d permission=write shared_destination", dest.folderOwner), "")
}

func (dest fileDestination) requireExistingAccess(tx *gorm.DB, entry model.File) error {
	if dest.ID != 0 || dest.folderOwner == 0 || dest.folderOwner == entry.UserID {
		return nil
	}
	return requireFilePermission(tx, dest.folderOwner, entry, true)
}

func requireMutableWorkspaceEntry(tx *gorm.DB, uid int64, file model.File) error {
	ws, err := fileWorkspace(tx, file)
	if err != nil {
		return err
	}
	if ws.ID == 0 {
		return requireFilePermission(tx, uid, file, true)
	}
	if *ws.RootFileID == file.ID {
		return contract.ErrForbidden
	}
	return requireWorkspaceRole(tx, uid, ws, true)
}
