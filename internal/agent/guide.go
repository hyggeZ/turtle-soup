package agent

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type GuideEntry struct {
	EventID  int64  `json:"eventId"`
	Question string `json:"question"`
	Result   string `json:"result"`
}

type Guide struct {
	Entries      []GuideEntry `json:"entries"`
	NextQuestion string       `json:"nextQuestion"`
	FocusEventID int64        `json:"focusEventId,omitempty"`
	ConflictIDs  []int64      `json:"conflictEventIds,omitempty"`
	HintLevels   int          `json:"hintLevels"`
	Hint         string       `json:"hint,omitempty"`
}

func (h *Handler) guide(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	user, ok := h.user(c)
	if !ok {
		return
	}
	id, ok := gameID(c)
	if !ok {
		return
	}
	level, err := strconv.Atoi(c.DefaultQuery("level", "0"))
	if err != nil || level < 0 || level > 3 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择有效提示档位"})
		return
	}
	guide, err := h.store.guide(c.Request.Context(), user, id, level)
	if err != nil {
		h.replyError(c, err)
		return
	}
	c.JSON(http.StatusOK, guide)
}

func (s *Store) guide(ctx context.Context, user, id int64, level int) (Guide, error) {
	var count int
	var hint string
	// Select a single explicitly requested hint. The answer and fact table never enter this projection.
	err := s.db.QueryRow(ctx, `SELECT jsonb_array_length(COALESCE(truth->'hints','[]'::jsonb)),
		CASE WHEN $3::int>0 THEN COALESCE(truth->'hints'->>($3::int-1),'') ELSE '' END
		FROM ai_games WHERE id=$1 AND user_id=$2 AND status='active'`, id, user, level).Scan(&count, &hint)
	if errors.Is(err, pgx.ErrNoRows) {
		return Guide{}, ErrNotFound
	}
	if err != nil {
		return Guide{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT id,body,result FROM ai_events WHERE game_id=$1 AND kind='question'
		AND result IN ('是','否','无关') ORDER BY id DESC LIMIT 100`, id)
	if err != nil {
		return Guide{}, err
	}
	defer rows.Close()
	entries := make([]GuideEntry, 0)
	for rows.Next() {
		var entry GuideEntry
		if err := rows.Scan(&entry.EventID, &entry.Question, &entry.Result); err != nil {
			return Guide{}, err
		}
		entries = append(entries, entry)
	}
	direction, focus, conflicts := guideDirection(entries)
	return Guide{Entries: entries, NextQuestion: direction, FocusEventID: focus, ConflictIDs: conflicts, HintLevels: count, Hint: hint}, rows.Err()
}

func guideDirection(entries []GuideEntry) (string, int64, []int64) {
	if len(entries) == 0 {
		return "先从汤面选一个人物、时间或物件，一次只问一个可以用是或否回答的问题。", 0, nil
	}
	seen := make(map[string]GuideEntry)
	for _, entry := range entries {
		key := strings.TrimRight(strings.Join(strings.Fields(entry.Question), ""), "?？")
		if key == "" || (entry.Result != "是" && entry.Result != "否") {
			continue
		}
		if previous, ok := seen[key]; ok && previous.Result != entry.Result {
			return "同一句问题得到过不同回答，可以换一个更具体的问法，重新核对。", 0, []int64{previous.EventID, entry.EventID}
		}
		seen[key] = entry
	}
	for _, entry := range entries {
		if entry.Result == "是" {
			return "沿这条已确认的线索，试着单独核对发生时间、原因或人物关系。", entry.EventID, nil
		}
	}
	return "回看汤面里还没问过的细节，换一个对象提问。得到「无关」的问题不必当作已排除的事实。", 0, nil
}
