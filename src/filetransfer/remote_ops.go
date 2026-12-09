package filetransfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/didou07/dcc-lite/src/core"
)

func (m *Manager) List(ctx context.Context, sessionID, remotePath string) ([]core.FileEntry, error) {
	session, err := m.get(sessionID)
	if err != nil {
		return nil, err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return nil, ErrSessionNotFound
	}
	entries, err := session.adapter.List(ctx, remotePath)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func (m *Manager) DownloadFile(ctx context.Context, sessionID, remotePath, localPath string) error {
	return m.withAdapter(sessionID, func(adapter core.FileTransfer) error {
		return adapter.Download(ctx, remotePath, localPath, nil)
	})
}

func (m *Manager) UploadFile(ctx context.Context, sessionID, localPath, remotePath string) error {
	return m.withAdapter(sessionID, func(adapter core.FileTransfer) error {
		return adapter.Upload(ctx, localPath, remotePath, nil)
	})
}

func (m *Manager) Mkdir(ctx context.Context, sessionID, remotePath string) error {
	return m.withAdapter(sessionID, func(adapter core.FileTransfer) error { return adapter.Mkdir(ctx, remotePath) })
}

func (m *Manager) Rename(ctx context.Context, sessionID, oldPath, newPath string) error {
	return m.withAdapter(sessionID, func(adapter core.FileTransfer) error { return adapter.Rename(ctx, oldPath, newPath) })
}

// withWorker runs a long operation on its own connection when the receiver allows one, so browsing
// the same session is not blocked until it finishes.
func (m *Manager) withWorker(ctx context.Context, sessionID string, fn func(core.FileTransfer) error) error {
	session, err := m.get(sessionID)
	if err != nil {
		return err
	}
	adapter, release, err := m.transferAdapter(ctx, session)
	if err != nil {
		return err
	}
	defer release()
	return fn(adapter)
}

func (m *Manager) Remove(ctx context.Context, sessionID, remotePath string, directory bool) error {
	if !directory {
		return m.withAdapter(sessionID, func(adapter core.FileTransfer) error {
			return adapter.Remove(ctx, remotePath, false)
		})
	}
	clean := path.Clean(remotePath)
	if clean == "/" || clean == "." || clean == "" {
		return errors.New("refusing to delete the root folder")
	}
	return m.withWorker(ctx, sessionID, func(adapter core.FileTransfer) error {
		budget := maxDirectoryEntries
		return removeTree(ctx, adapter, clean, 0, &budget, nil)
	})
}

// listForDelete lists a folder with hidden files when the adapter can, because a folder that still
// holds an unlisted item cannot be removed.
func listForDelete(ctx context.Context, adapter core.FileTransfer, dir string) ([]core.FileEntry, error) {
	if all, ok := adapter.(interface {
		ListAll(context.Context, string) ([]core.FileEntry, error)
	}); ok {
		return all.ListAll(ctx, dir)
	}
	return adapter.List(ctx, dir)
}

func removeTree(ctx context.Context, adapter core.FileTransfer, dir string, depth int, budget *int, onItem func()) error {
	if onItem == nil {
		onItem = func() {}
	}
	if depth > maxDirectoryDepth {
		return errors.New("folder is nested too deeply to delete")
	}
	entries, err := listForDelete(ctx, adapter, dir)
	if err != nil {
		return err
	}
	// One item that cannot be deleted must not stop the rest: everything that can go, goes, and the
	// user is told exactly which items stayed.
	var failures []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if *budget--; *budget < 0 {
			return errors.New("folder has too many items to delete in one step")
		}
		if entry.Name == "" || entry.Name == "." || entry.Name == ".." {
			continue
		}
		child := path.Join(dir, entry.Name)
		isLink := strings.HasPrefix(entry.Mode, "l")
		if entry.IsDir && !isLink {
			if err := removeTree(ctx, adapter, child, depth+1, budget, onItem); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failures = append(failures, err.Error())
			}
			continue
		}
		if err := adapter.Remove(ctx, child, false); err != nil {
			if isLink {
				// A link to a folder is removed like a folder entry on some servers.
				if retry := adapter.Remove(ctx, child, true); retry == nil {
					onItem()
					continue
				}
			}
			failures = append(failures, fmt.Sprintf("%s: %v", child, err))
		} else {
			onItem()
		}
	}
	if len(failures) > 0 {
		shown := failures
		if len(shown) > 3 {
			shown = append(append([]string{}, failures[:3]...), fmt.Sprintf("and %d more", len(failures)-3))
		}
		return fmt.Errorf("could not delete everything in %s (%d item(s) left): %s", dir, len(failures), strings.Join(shown, "; "))
	}
	if err := adapter.Remove(ctx, dir, true); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not empty") {
			// Something the listing did not show is still inside; look once more and clear it.
			if left, listErr := listForDelete(ctx, adapter, dir); listErr == nil && len(left) > 0 && depth < maxDirectoryDepth {
				if again := removeTree(ctx, adapter, dir, depth+1, budget, onItem); again == nil {
					return nil
				}
			}
			return fmt.Errorf("%s still has items the receiver does not list (hidden or protected): %w", dir, err)
		}
		return err
	}
	onItem()
	return nil
}

func (m *Manager) Chmod(ctx context.Context, sessionID, remotePath string, mode uint32) error {
	return m.withAdapter(sessionID, func(adapter core.FileTransfer) error { return adapter.Chmod(ctx, remotePath, mode) })
}

func (m *Manager) Copy(ctx context.Context, sessionID, srcPath, dstPath string, overwrite bool) error {
	if err := validateRemotePath(srcPath); err != nil {
		return err
	}
	if err := validateRemotePath(dstPath); err != nil {
		return err
	}
	if dstPath == srcPath || strings.HasPrefix(dstPath, strings.TrimSuffix(srcPath, "/")+"/") {
		return errors.New("cannot copy a folder into itself")
	}
	return m.withWorker(ctx, sessionID, func(adapter core.FileTransfer) error {
		entries, err := adapter.List(ctx, path.Dir(srcPath))
		if err != nil {
			return fmt.Errorf("look up source: %w", err)
		}
		var srcEntry core.FileEntry
		found := false
		for _, entry := range entries {
			if entry.Name == path.Base(srcPath) {
				srcEntry, found = entry, true
				break
			}
		}
		if !found {
			return errors.New("source no longer exists")
		}
		if strings.HasPrefix(srcEntry.Mode, "l") {
			return errors.New("copying symbolic links is not supported")
		}
		if err := checkRemoteDestination(ctx, adapter, dstPath, srcEntry.IsDir, overwrite); err != nil {
			return err
		}
		if srcEntry.IsDir {
			count := 0
			return copyRemoteDirectory(ctx, adapter, srcPath, dstPath, overwrite, 0, &count)
		}
		return copyRemoteFile(ctx, adapter, srcPath, dstPath, srcEntry.Mode)
	})
}

func copyRemoteFile(ctx context.Context, adapter core.FileTransfer, src, dst, mode string) error {
	dir, err := os.MkdirTemp("", "dcclite-copy-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmpPath := filepath.Join(dir, "copy")
	if err := adapter.Download(ctx, src, tmpPath, nil); err != nil {
		return fmt.Errorf("read source for copy: %w", err)
	}
	if err := adapter.Upload(ctx, tmpPath, dst, nil); err != nil {
		return err
	}
	if perm, ok := parseRemoteMode(mode); ok {
		_ = adapter.Chmod(ctx, dst, perm&0o7777)
	}
	return nil
}

func copyRemoteDirectory(ctx context.Context, adapter core.FileTransfer, srcRoot, dstRoot string, overwrite bool, depth int, count *int) error {
	if depth > maxDirectoryDepth {
		return errors.New("folder copy exceeds the maximum directory depth")
	}
	if err := ensureRemoteDirectory(ctx, adapter, dstRoot, overwrite); err != nil {
		return err
	}
	entries, err := adapter.List(ctx, srcRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		*count++
		if *count > maxDirectoryEntries {
			return errors.New("folder copy exceeds the maximum entry count")
		}
		if invalidFTPArgument(entry.Name) || strings.ContainsAny(entry.Name, "/\\") {
			return fmt.Errorf("unsupported file name: %q", entry.Name)
		}
		if strings.HasPrefix(entry.Mode, "l") {
			return fmt.Errorf("folder copy does not follow symbolic links: %s", entry.Name)
		}
		srcChild := path.Join(srcRoot, entry.Name)
		dstChild := path.Join(dstRoot, entry.Name)
		if entry.IsDir {
			if err := copyRemoteDirectory(ctx, adapter, srcChild, dstChild, overwrite, depth+1, count); err != nil {
				return err
			}
			continue
		}
		if err := checkRemoteDestination(ctx, adapter, dstChild, false, overwrite); err != nil {
			return err
		}
		if err := copyRemoteFile(ctx, adapter, srcChild, dstChild, entry.Mode); err != nil {
			return err
		}
	}
	return nil
}

func RemoteParent(value string) string { return path.Dir(value) }
