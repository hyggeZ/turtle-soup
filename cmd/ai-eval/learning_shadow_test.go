package main

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"testing"
	"turtle-soup/internal/learning"
	"turtle-soup/internal/testfixture"
)

func TestShadowBounds(t *testing.T) {
	var b boundedScores
	if _, err := b.Write(make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte{0}); err == nil {
		t.Fatal("unbounded output")
	}
	for _, values := range [][]float64{nil, {math.NaN()}, {-0.5}, {1.01}} {
		if learning.Probabilities(values, 1) == nil {
			t.Fatal("invalid score")
		}
	}
	if _, err := (shadowConfig{}).scores(t.Context(), make([]learning.PublicPair, 501)); err == nil {
		t.Fatal("unbounded input")
	}
}

// Optional local acceptance with a real adapter; CI does not download weights.
func TestLocalShadowPipeline(t *testing.T) {
	if os.Getenv("TEST_LORA") != "1" {
		t.Skip("set TEST_LORA with a verified local adapter")
	}
	db := testfixture.Postgres(t)
	ctx := t.Context()
	t.Chdir("../..")
	config := shadowConfig{python: os.Getenv("TEST_LORA_PYTHON"), base: ".local/uer-tiny", adapter: os.Getenv("TEST_LORA_ADAPTER")}
	report, err := os.ReadFile("docs/engineering/evidence/learning-lora-secondary.json")
	if err != nil {
		t.Fatal(err)
	}
	var verified struct{ LoRA experiment }
	if err := json.Unmarshal(report, &verified); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
 INSERT INTO users(username,password_hash) SELECT 'shadow_'||i,'unused' FROM generate_series(1,3)i;
 INSERT INTO soups(author_id,title,surface,answer,genre,difficulty,horror) VALUES
 (2,'空的鱼缸','鱼缸里没有水，却每天投喂。','不要发送此字段','本格',3,0),
 (2,'车票','列车没有到站，旅客都提前走了。','不要发送此字段','本格',3,0);
 INSERT INTO creator_runs(owner_id,skill,status) VALUES(1,'reference','completed');
 INSERT INTO creator_reference_feedback(run_id,soup_id,version,query_hash,query_text,label,revision,consent)
 SELECT 1,id,version,'x','空鱼缸为什么投鱼食',CASE WHEN id=1 THEN 'helpful' ELSE 'irrelevant' END,1,true FROM soups;
 INSERT INTO learning_reviews(run_id,soup_id,revision,reviewer_id,approved)
 SELECT 1,id,1,3,true FROM soups`); err != nil {
		t.Fatal(err)
	}
	store := learning.Store{DB: db}
	score := func(ctx context.Context, pairs []learning.PublicPair) ([]float64, error) {
		if len(pairs) != 2 {
			t.Fatal(len(pairs))
		}
		return config.scores(ctx, pairs)
	}
	summary, err := store.Shadow(ctx, score, *verified.LoRA.Threshold)
	if err != nil {
		t.Fatal(err)
	}
	d, err := store.Dashboard(ctx, 3)
	if err != nil || d.Shadow == nil || *d.Shadow != summary || d.Active != 0 || d.Candidate != 0 {
		t.Fatal("invalid shadow state", err)
	}
	t.Logf("controlled pair counts %+v", summary)
	if _, err = db.Exec(ctx, "UPDATE creator_reference_feedback SET label=NULL,consent=false,query_text=NULL,revision=revision+1 WHERE soup_id=2"); err != nil {
		t.Fatal(err)
	}
	if d, err := store.Dashboard(ctx, 3); err != nil || d.Shadow != nil {
		t.Fatal("retained stale stats", err)
	}
}
