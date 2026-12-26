package learning

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrConflict = errors.New("学习记录已变化或条件不足")

type Store struct{ DB *pgxpool.Pool }

type Action struct {
	Name      string `json:"action"`
	Run       int64  `json:"runId"`
	Soup      int64  `json:"soupId"`
	Revision  int64  `json:"revision"`
	Epoch     int64  `json:"epoch"`
	Candidate int64  `json:"candidate"`
}
type Review struct {
	Run      int64  `json:"runId" db:"run_id"`
	Soup     int64  `json:"soupId" db:"soup_id"`
	Revision int64  `json:"revision"`
	Query    string `json:"query" db:"query_text"`
	Title    string `json:"title"`
	Surface  string `json:"surface"`
	Helpful  bool   `json:"helpful"`
}
type Record struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at" db:"created_at"`
	Action    string    `json:"action"`
	Candidate int64     `json:"candidate"`
}
type Dashboard struct {
	Shadow    *ShadowReport `json:"shadow,omitempty"`
	Queue     []Review      `json:"queue"`
	Pending   int           `json:"pending"`
	Approved  int           `json:"approved"`
	History   []Record      `json:"history"`
	Epoch     int64         `json:"epoch"`
	Published int64         `json:"published"`
	Active    int64         `json:"active"`
	Candidate int64         `json:"candidate"`
	Report    Report        `json:"report"`
}

const currentReport = `
 SELECT c.id,c.report FROM learning_candidates c JOIN learning_snapshot v USING(fingerprint)
 WHERE c.algorithm=$1`

func (s Store) Dashboard(ctx context.Context, admin int64) (Dashboard, error) {
	var d Dashboard
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return d, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, "SELECT epoch,coalesce(published,0) FROM learning_control").Scan(&d.Epoch, &d.Published)
	if err != nil {
		return d, err
	}
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE review_id IS NULL AND owner_id<>$1),count(*) FILTER(WHERE approved) FROM learning_queue`, admin).Scan(&d.Pending, &d.Approved)
	if err != nil {
		return d, err
	}
	rows, err := tx.Query(ctx, `SELECT run_id,soup_id,revision,query_text,title,surface,helpful FROM learning_queue
 WHERE review_id IS NULL AND owner_id<>$1 ORDER BY run_id,soup_id LIMIT 50`, admin)
	if err != nil {
		return d, err
	}
	d.Queue, err = pgx.CollectRows(rows, pgx.RowToStructByName[Review])
	if err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `SELECT id,created_at,action,coalesce(candidate,0) AS candidate FROM learning_log ORDER BY id DESC LIMIT 5`)
	if err != nil {
		return d, err
	}
	d.History, err = pgx.CollectRows(rows, pgx.RowToStructByName[Record])
	if err != nil {
		return d, err
	}
	err = tx.QueryRow(ctx, currentReport, Algorithm).Scan(&d.Candidate, &d.Report)
	if errors.Is(err, pgx.ErrNoRows) {
		d.Report.Reason = "等待审核或重新评测当前样本"
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	if d.Published == d.Candidate && d.Report.Ready {
		d.Active = d.Candidate
	}
	var report ShadowReport
	var id int64
	err = tx.QueryRow(ctx, currentReport, ShadowAlgorithm).Scan(&id, &report)
	if err == nil {
		d.Shadow = &report
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	return d, tx.Commit(ctx)
}

// Only the released snapshot may influence retrieval. One SQL statement
// verifies consent, review revision, visibility and expiry on every read.
func (s Store) Live(ctx context.Context) (Weights, bool) {
	ctx, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	var report Report
	var candidate int64
	err := s.DB.QueryRow(ctx, currentReport+" AND c.id=(SELECT published FROM learning_control)", Algorithm).Scan(&candidate, &report)
	return report.Weights, err == nil && report.Ready && report.Trained
}

func build(ctx context.Context, tx pgx.Tx) (int64, error) {
	var id int64
	samples, fingerprint, err := snapshot(ctx, tx)
	if err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, "SELECT id FROM learning_candidates WHERE algorithm=$1 AND fingerprint=$2", Algorithm, fingerprint).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	raw, err := json.Marshal(Train(samples))
	if err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO learning_candidates(algorithm,fingerprint,report) VALUES($1,$2,$3) RETURNING id`, Algorithm, fingerprint, raw).Scan(&id)
	return id, err
}

// Serialize short admin mutations across replicas. Feedback remains independent
// of this lock and invalidates stale releases through the serving-time join.
func (s Store) Apply(ctx context.Context, admin int64, a Action) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var epoch, published, candidate int64
	if err := tx.QueryRow(ctx, "SELECT epoch,coalesce(published,0) FROM learning_control FOR UPDATE").Scan(&epoch, &published); err != nil {
		return err
	}
	switch a.Name {
	case "approve", "exclude":
		tag, err := tx.Exec(ctx, `INSERT INTO learning_reviews(run_id,soup_id,revision,reviewer_id,approved)
 SELECT run_id,soup_id,revision,$1,$5 FROM learning_queue
 WHERE run_id=$2 AND soup_id=$3 AND revision=$4 AND owner_id<>$1 AND review_id IS NULL ON CONFLICT DO NOTHING`, admin, a.Run, a.Soup, a.Revision, a.Name == "approve")
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		if a.Name == "approve" {
			candidate, err = build(ctx, tx)
			if err != nil {
				return err
			}
		}
	case "rebuild":
		candidate, err = build(ctx, tx)
		if err != nil {
			return err
		}
	case "publish", "rollback":
		if epoch != a.Epoch {
			return ErrConflict
		}
		if a.Name == "publish" {
			var report Report
			err = tx.QueryRow(ctx, currentReport, Algorithm).Scan(&candidate, &report)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			if !report.Ready || !report.Trained || candidate != a.Candidate || candidate == published {
				return ErrConflict
			}
		} else if published == 0 {
			return ErrConflict
		}
		if _, err = tx.Exec(ctx, `UPDATE learning_control SET epoch=epoch+1,published=nullif($1::bigint,0)`, candidate); err != nil {
			return err
		}
		if a.Name == "rollback" {
			candidate = published
		}
	default:
		return ErrConflict
	}
	_, err = tx.Exec(ctx, "INSERT INTO learning_log(actor_id,action,candidate) VALUES($1,$2,nullif($3::bigint,0))", admin, a.Name, candidate)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type sampleReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func snapshot(ctx context.Context, tx sampleReader) ([]Example, string, error) {
	// All fields (including the fingerprint) come from one MVCC snapshot.
	rows, err := tx.Query(ctx, `SELECT owner_id,soup_id,query_text,title,surface,helpful,fingerprint
 FROM learning_samples CROSS JOIN learning_snapshot ORDER BY review_id`)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var samples []Example
	var fingerprint string
	for rows.Next() {
		var e Example
		if err := rows.Scan(&e.Owner, &e.Soup, &e.Query, &e.Title, &e.Surface, &e.Helpful, &fingerprint); err != nil {
			return nil, "", err
		}
		samples = append(samples, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(samples) == 0 {
		return nil, "", ErrConflict
	}

	return samples, fingerprint, nil
}
