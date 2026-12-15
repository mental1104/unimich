BEGIN;
SET LOCAL lock_timeout='3s';
CREATE TABLE fork_semantic_control (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), paused boolean NOT NULL DEFAULT true,
 model text NOT NULL, epoch int NOT NULL DEFAULT 0, failures int NOT NULL DEFAULT 0,
 retries int NOT NULL DEFAULT 0, updated timestamptz DEFAULT now()
);
INSERT INTO fork_semantic_control(model) VALUES('nllb-clip-base-siglip__v1');
CREATE TABLE fork_semantic_prompt(model text, prompt text, embedding vector(768) NOT NULL, PRIMARY KEY(model,prompt));
CREATE TABLE fork_semantic_recipe(id text PRIMARY KEY, signature text NOT NULL, epoch int NOT NULL, version int NOT NULL);
CREATE TABLE fork_semantic_state(asset uuid PRIMARY KEY REFERENCES asset(id) ON DELETE CASCADE,
 image bytea NOT NULL, vec text NOT NULL, epoch int NOT NULL, model text NOT NULL);
CREATE INDEX fork_semantic_epoch ON fork_semantic_state(epoch,asset);
CREATE TABLE fork_semantic_match(asset uuid REFERENCES fork_semantic_state(asset) ON DELETE CASCADE,
 term text REFERENCES fork_semantic_recipe(id) ON DELETE CASCADE, score real NOT NULL, formal boolean NOT NULL,
 epoch int NOT NULL, source text NOT NULL, PRIMARY KEY(asset,term));
CREATE INDEX fork_semantic_lookup ON fork_semantic_match(term,formal,asset);
CREATE TABLE fork_semantic_feedback(asset uuid REFERENCES asset(id) ON DELETE CASCADE,
 owner uuid NOT NULL,term text NOT NULL, confirmed boolean NOT NULL, updated timestamptz DEFAULT now(), PRIMARY KEY(owner,term,asset));
CREATE FUNCTION fork_semantic_expire() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM fork_semantic_state WHERE asset=OLD."assetId";
 RETURN NULL;
END $$;
CREATE TRIGGER fork_semantic_expire AFTER UPDATE OR DELETE ON smart_search FOR EACH ROW EXECUTE FUNCTION fork_semantic_expire();
CREATE FUNCTION fork_semantic_reset() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM fork_semantic_state;
 RETURN NULL;
END $$;
CREATE TRIGGER fork_semantic_reset AFTER TRUNCATE ON smart_search FOR EACH STATEMENT EXECUTE FUNCTION fork_semantic_reset();
COMMIT;
