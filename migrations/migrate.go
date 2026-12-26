// Package migrations 管理启动时需要补建的数据表。
package migrations

import (
	"context"
	_ "embed"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed 001_auth.sql
var authSQL string

//go:embed 002_forum.sql
var forumSQL string

//go:embed 003_game.sql
var gameSQL string

//go:embed 004_roles.sql
var rolesSQL string

//go:embed 005_game_integrity.sql
var gameIntegritySQL string

//go:embed 006_agent.sql
var agentSQL string

//go:embed 007_comments.sql
var commentsSQL string

//go:embed 008_soup_manage.sql
var soupManageSQL string

//go:embed 009_ai_global_usage.sql
var aiGlobalUsageSQL string

//go:embed 010_user_profile.sql
var userProfileSQL string

//go:embed 011_room_lifecycle.sql
var roomLifecycleSQL string

//go:embed 012_comment_cursor.sql
var commentCursorSQL string

//go:embed 013_soup_moderation.sql
var soupModerationSQL string

//go:embed 014_publish_limits.sql
var commentPublishLimitSQL string

//go:embed 015_waiting_room_moderation.sql
var waitingRoomModerationSQL string

//go:embed 016_room_answer_parent_index.sql
var roomAnswerParentIndexSQL string

//go:embed 017_room_event_reply_index.sql
var roomEventReplyIndexSQL string

//go:embed 018_admin_audit_logs.sql
var adminAuditLogsSQL string

//go:embed 019_soup_edit_version.sql
var soupEditVersionSQL string

//go:embed 020_puzzle_truth.sql
var puzzleTruthSQL string

//go:embed 021_public_feed_cache.sql
var publicFeedCacheSQL string

//go:embed 022_qa_jobs.sql
var qaJobsSQL string

//go:embed 023_creator_runs.sql
var creatorRunsSQL string

//go:embed 024_creator_playtests.sql
var creatorPlaytestsSQL string

//go:embed 025_creator_reference_index.sql
var creatorReferenceIndexSQL string

//go:embed 026_room_live_coordination.sql
var roomLiveCoordinationSQL string

//go:embed 027_reference_feedback.sql
var referenceFeedbackSQL string

//go:embed 028_learning_lab.sql
var learningLabSQL string

// Apply 只执行尚未应用的脚本；锁避免多进程同时改表。
func Apply(ctx context.Context, db *pgxpool.Pool) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(20261111)`); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	if err != nil {
		return err
	}
	scripts := []string{
		authSQL, forumSQL, gameSQL, rolesSQL, gameIntegritySQL, agentSQL, commentsSQL, soupManageSQL,
		aiGlobalUsageSQL, userProfileSQL, roomLifecycleSQL, commentCursorSQL, soupModerationSQL, commentPublishLimitSQL,
		waitingRoomModerationSQL, roomAnswerParentIndexSQL, roomEventReplyIndexSQL, adminAuditLogsSQL, soupEditVersionSQL,
		puzzleTruthSQL, publicFeedCacheSQL, qaJobsSQL, creatorRunsSQL, creatorPlaytestsSQL, creatorReferenceIndexSQL,
		roomLiveCoordinationSQL, referenceFeedbackSQL, learningLabSQL,
	}
	for i, script := range scripts {
		version := i + 1
		var applied bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if _, err := tx.Exec(ctx, script); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES($1)`, version); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
