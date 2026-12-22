package conversation

// This file answers operator_stores: one summary per store, so the human can trace each
// database file back to its project folder. It also answers operator_delete_store.

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"

	"github.com/witseko/agentcy/internal/core"
	"github.com/witseko/agentcy/internal/store"
	"github.com/witseko/agentcy/internal/wire"
)

// selectStoreSummary reads a store's number of conversations, how many are open, and
// its last activity.
// Message IDs grow with time, so the newest message is the one with the highest ID.
const selectStoreSummary = `SELECT (SELECT count(*) FROM conversation), ` +
	`(SELECT count(*) FROM conversation WHERE conversation.open = 1), ` +
	`(SELECT max(activity) FROM (SELECT (SELECT message.created FROM message ORDER BY message.id DESC LIMIT 1) AS activity ` +
	`UNION ALL SELECT max(conversation.created) FROM conversation))`

// selectStoreDirectories reads a store's recorded project folders, the folder of the
// newest conversation first.
const selectStoreDirectories = `SELECT conversation.directory FROM conversation WHERE conversation.directory IS NOT NULL ` +
	`GROUP BY conversation.directory ORDER BY max(coalesce(conversation.created, -1)) DESC, max(conversation.rowid) DESC`

// storeSummary is one store as operator_stores reports it.
type storeSummary struct {
	key           string
	directory     sql.NullString
	conversations int64
	open          int64
	lastActivity  sql.NullInt64
}

// listStores summarizes every store, the most recently active first. A store that fails to
// open or to answer is skipped and logged.
func (handler *Handler) listStores(ctx context.Context) (wire.Value, error) {
	keys, err := handler.stores.WorkspaceKeys()
	if err != nil {
		return wire.Value{}, err
	}
	summaries := make([]storeSummary, 0, len(keys))
	for _, key := range keys {
		summary := storeSummary{key: key}
		_, err := handler.readResult(ctx, key, func(ctx context.Context, tx *sql.Tx) (wire.Value, error) {
			if err := tx.QueryRowContext(ctx, selectStoreSummary).Scan(&summary.conversations, &summary.open, &summary.lastActivity); err != nil {
				return wire.Value{}, err
			}
			directory, err := storeDirectory(ctx, tx)
			summary.directory = directory
			return wire.Value{}, err
		})
		if err != nil {
			handler.logger.Printf("store list skipped store %s: %v", key, err)
			continue
		}
		summaries = append(summaries, summary)
	}
	slices.SortStableFunc(summaries, func(left, right storeSummary) int {
		if left.lastActivity.Valid != right.lastActivity.Valid {
			if left.lastActivity.Valid {
				return -1
			}
			return 1
		}
		return cmp.Compare(right.lastActivity.Int64, left.lastActivity.Int64)
	})
	stores := make([]wire.Value, 0, len(summaries))
	for _, summary := range summaries {
		entry := wire.NewObject()
		entry.Set("key", wire.TextValue(summary.key))
		entry.Set("directory", nullableText(summary.directory))
		entry.Set("conversations", wire.IntValue(summary.conversations))
		entry.Set("open", wire.IntValue(summary.open))
		entry.Set("last_activity", nullableInt(summary.lastActivity))
		stores = append(stores, entry)
	}
	return singleField("stores", wire.ListValue(stores)), nil
}

// The errors and the log line of a store deletion.
const (
	unknownStore        = "Unknown workplace"
	storeHasRunningWork = "A launched worker is still running in this workplace. Close its chat, wait until the worker stops, then delete again"
	deletedStoreFiles   = "Could not delete the shared files of a deleted store"
)

const (
	selectConversationIDs = `SELECT conversation.id FROM conversation`
	selectStoredBlobs     = `SELECT shared_file.blob FROM shared_file`
)

// deleteStore permanently deletes a store with its conversations and shared files. It is
// refused while a launched worker runs, because the core could no longer stop that run.
// The outcome ends the waiting reads and session streams of every deleted conversation.
func (handler *Handler) deleteStore(ctx context.Context, key string) (core.Outcome, error) {
	var conversations, blobs []string
	err := handler.stores.Delete(ctx, key, func(tx *sql.Tx) error {
		pending, err := hasPendingAssignment(ctx, tx)
		if err != nil {
			return err
		}
		if pending {
			return reject(storeHasRunningWork)
		}
		if conversations, err = textColumn(ctx, tx, selectConversationIDs); err != nil {
			return err
		}
		blobs, err = textColumn(ctx, tx, selectStoredBlobs)
		return err
	})
	if errors.Is(err, store.ErrStoreNotFound) || errors.Is(err, store.ErrStoreDeleted) {
		return core.Outcome{}, reject(unknownStore)
	}
	if err != nil {
		return core.Outcome{}, err
	}
	if handler.files != nil {
		if err := handler.files.Remove(blobs); err != nil {
			handler.logger.Print(deletedStoreFiles)
		}
	}
	outcome := core.Outcome{Result: singleField("deleted", wire.BoolValue(true))}
	for _, conversation := range conversations {
		room := core.Room{Workspace: key, Conversation: conversation}
		outcome.Notify = append(outcome.Notify, room)
		outcome.RevokeSessions = append(outcome.RevokeSessions, core.SessionTarget{Room: room})
	}
	return outcome, nil
}

// textColumn reads the only column of a query without arguments.
func textColumn(ctx context.Context, tx *sql.Tx, query string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// storeDirectory returns the newest recorded project folder of a store that still exists,
// so a removed worktree does not hide the store. When none exists it returns the newest
// folder, and null when the store records none.
func storeDirectory(ctx context.Context, tx *sql.Tx) (sql.NullString, error) {
	rows, err := tx.QueryContext(ctx, selectStoreDirectories)
	if err != nil {
		return sql.NullString{}, err
	}
	defer rows.Close()
	var newest sql.NullString
	for rows.Next() {
		var directory string
		if err := rows.Scan(&directory); err != nil {
			return sql.NullString{}, err
		}
		if !newest.Valid {
			newest = sql.NullString{String: directory, Valid: true}
		}
		if info, statErr := os.Stat(directory); statErr == nil && info.IsDir() {
			return sql.NullString{String: directory, Valid: true}, nil
		}
	}
	return newest, rows.Err()
}
