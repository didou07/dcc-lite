package filetransfer

import (
	"context"
	"errors"
	"path"
	"time"

	"github.com/didou07/dcc-lite/src/core"
)

// StartDelete queues the removal of one remote file or folder as a task, so a big folder shows
// progress, can be cancelled, and does not hold up browsing the receiver.
func (m *Manager) StartDelete(sessionID, remotePath string, isDirectory bool) (TaskInfo, error) {
	session, err := m.get(sessionID)
	if err != nil {
		return TaskInfo{}, err
	}
	if err := validateRemotePath(remotePath); err != nil {
		return TaskInfo{}, err
	}
	clean := path.Clean(remotePath)
	if clean == "/" || clean == "." || clean == "" {
		return TaskInfo{}, errors.New("refusing to delete the root folder")
	}
	id, err := newFileID()
	if err != nil {
		return TaskInfo{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	entry := &taskEntry{
		info:    TaskInfo{ID: id, SessionID: sessionID, Direction: "delete", IsDirectory: isDirectory, RemotePath: clean, State: "queued", CreatedAt: now, UpdatedAt: now},
		cancel:  cancel,
		session: session,
	}
	var pruned []*taskEntry
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return TaskInfo{}, errors.New("file transfer manager is closed")
	}
	if len(m.tasks) >= maxTransferTasks {
		pruned = m.pruneTasksLocked()
		if len(m.tasks) >= maxTransferTasks {
			m.mu.Unlock()
			for _, stale := range pruned {
				m.cleanupTaskArtifacts(stale)
			}
			cancel()
			return TaskInfo{}, errors.New("transfer task queue is full")
		}
	}
	m.nextRank++
	entry.rank = m.nextRank
	entry.ticket = m.slots.enqueue(id, entry.rank)
	m.tasks[id] = entry
	m.mu.Unlock()
	for _, stale := range pruned {
		m.cleanupTaskArtifacts(stale)
	}
	initial := entry.info
	go m.runTransfer(ctx, entry, false)
	return initial, nil
}

// executeDelete counts removed items in BytesDone; the total is unknown until the walk ends.
func executeDelete(ctx context.Context, task *taskEntry, adapter core.FileTransfer, progress func(core.TransferProgress)) error {
	var removed int64
	tick := func() {
		removed++
		progress(core.TransferProgress{BytesDone: removed})
	}
	if !task.info.IsDirectory {
		if err := adapter.Remove(ctx, task.info.RemotePath, false); err != nil {
			return err
		}
		tick()
		return nil
	}
	budget := maxDirectoryEntries
	return removeTree(ctx, adapter, task.info.RemotePath, 0, &budget, tick)
}
