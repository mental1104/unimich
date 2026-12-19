-- 只保存派生结果。停用时保留这两张表即可回退 API，不触碰正式标签或相簿。
BEGIN;
SET LOCAL lock_timeout='2s';
CREATE TABLE public.fork_tag_rule (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 owner uuid NOT NULL REFERENCES public."user"(id) ON DELETE CASCADE,
 tag uuid NOT NULL REFERENCES public.tag(id) ON DELETE CASCADE,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 100),
 conditions jsonb NOT NULL,
 history boolean NOT NULL DEFAULT false,
 created timestamptz NOT NULL DEFAULT now(),
 enabled boolean NOT NULL DEFAULT true,
 checked timestamptz,
 sweep timestamptz,
 due timestamptz NOT NULL DEFAULT now(),
 failures integer NOT NULL DEFAULT 0,
 UNIQUE(owner,name)
);
CREATE INDEX fork_tag_rule_due ON public.fork_tag_rule(due) WHERE enabled AND failures<3;
CREATE TABLE public.fork_tag_match (
 rule uuid NOT NULL REFERENCES public.fork_tag_rule(id) ON DELETE CASCADE,
 asset uuid NOT NULL REFERENCES public.asset(id) ON DELETE CASCADE,
 matched timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(rule,asset)
);
CREATE INDEX fork_tag_match_asset ON public.fork_tag_match(asset);
COMMIT;
