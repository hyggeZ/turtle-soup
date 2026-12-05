-- 作者判定依据属于题目版本。对局复制这份数据，玩家接口不返回。
ALTER TABLE soups ADD COLUMN truth JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(truth) = 'object');
ALTER TABLE ai_games ADD COLUMN truth JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(truth) = 'object');
ALTER TABLE ai_games ADD COLUMN soup_version BIGINT NOT NULL DEFAULT 0 CHECK (soup_version >= 0);

-- 仅记录判定引用的事实序号，便于核对误判，不保存模型解释或汤底摘录。
ALTER TABLE ai_events ADD COLUMN evidence JSONB NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(evidence) = 'array');
ALTER TABLE ai_events ADD COLUMN verified BOOLEAN NOT NULL DEFAULT FALSE;

-- 质检预算与单人对局独立；user_id=0 代表同一天所有账号合计。
CREATE TABLE ai_qa_daily_usage (
    usage_day DATE NOT NULL,
    user_id BIGINT NOT NULL CHECK (user_id >= 0),
    calls INTEGER NOT NULL CHECK (calls > 0),
    PRIMARY KEY (usage_day, user_id)
);
