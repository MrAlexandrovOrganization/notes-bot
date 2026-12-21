\set ON_ERROR_STOP on
BEGIN;
DO $$ BEGIN
 IF current_database() <> 'notes_health' THEN RAISE EXCEPTION 'wrong database'; END IF;
END $$;
SELECT pg_advisory_xact_lock(78271561);
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO health_apple, health_huawei, health_grafana;
CREATE TABLE IF NOT EXISTS public.health_migrations (
 version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now()
);
SELECT NOT EXISTS(SELECT FROM public.health_migrations WHERE version=1) AS pending \gset
\if :pending
CREATE TABLE public.measurements (
 source text NOT NULL CHECK (source IN ('apple','huawei')),
 sample_id text NOT NULL CHECK (length(sample_id) BETWEEN 1 AND 255),
 metric text, started_at timestamptz, ended_at timestamptz,
 value double precision, unit text, origin text, kind text,
 synced_at timestamptz NOT NULL DEFAULT now(),
 deleted boolean NOT NULL DEFAULT false,
 PRIMARY KEY (source,sample_id),
 CHECK (num_nonnulls(metric,started_at,ended_at,value,unit,origin,kind) =
        CASE WHEN deleted THEN 0 ELSE 7 END),
 CHECK (ended_at >= started_at AND abs(value) <= 1e12)
);
CREATE INDEX health_series ON public.measurements(source,metric,started_at) WHERE NOT deleted;
CREATE INDEX health_time ON public.measurements(started_at) WHERE NOT deleted;
ALTER TABLE public.measurements ENABLE ROW LEVEL SECURITY;
CREATE POLICY apple ON public.measurements TO health_apple USING (source='apple') WITH CHECK (source='apple');
CREATE POLICY huawei ON public.measurements TO health_huawei USING (source='huawei') WITH CHECK (source='huawei');
GRANT SELECT, INSERT, UPDATE ON public.measurements TO health_apple, health_huawei;
GRANT SELECT ON public.health_migrations TO health_apple, health_huawei;
CREATE VIEW public.health_metrics WITH (security_barrier=true) AS
 SELECT source, origin, metric, kind, started_at, ended_at, value, unit, synced_at
 FROM public.measurements WHERE NOT deleted;
GRANT SELECT ON public.health_metrics TO health_grafana;
INSERT INTO public.health_migrations(version) VALUES (1);
\endif
COMMIT;
