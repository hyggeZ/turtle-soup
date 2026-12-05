-- 由 PostgreSQL 为题目首屏分配版本。业务提交与换版本在同一事务内。
CREATE TABLE public_feed_version (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    generation UUID NOT NULL DEFAULT gen_random_uuid(),
    enabled BOOLEAN NOT NULL DEFAULT FALSE
);

INSERT INTO public_feed_version DEFAULT VALUES;

CREATE FUNCTION bump_public_feed_version() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    EXECUTE format('UPDATE %I.public_feed_version SET generation = gen_random_uuid() WHERE singleton AND enabled', TG_TABLE_SCHEMA);
    RETURN NULL;
END;
$$;

-- 汤面、公开状态和三个互动计数都在匿名首屏响应内。
CREATE TRIGGER soups_public_feed_version
AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON soups
FOR EACH STATEMENT EXECUTE FUNCTION bump_public_feed_version();

CREATE TRIGGER soup_likes_public_feed_version
AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON soup_likes
FOR EACH STATEMENT EXECUTE FUNCTION bump_public_feed_version();

CREATE TRIGGER soup_bookmarks_public_feed_version
AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON soup_bookmarks
FOR EACH STATEMENT EXECUTE FUNCTION bump_public_feed_version();

CREATE TRIGGER comments_public_feed_version
AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON comments
FOR EACH STATEMENT EXECUTE FUNCTION bump_public_feed_version();
