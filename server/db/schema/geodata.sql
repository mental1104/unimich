-- 从冻结 worker 迁移后的隔离库导出，仅供 sqlc 编译；不执行 DDL。
CREATE TABLE public.fork_geodata_name (
    "geonameId" integer NOT NULL,
    kind text NOT NULL,
    scope text NOT NULL,
    name text NOT NULL,
    country text NOT NULL,
    state text,
    "localizedName" text NOT NULL,
    aliases text[] NOT NULL
);

CREATE TABLE public.geodata_places (
    id integer NOT NULL,
    name character varying(200) NOT NULL,
    longitude double precision NOT NULL,
    latitude double precision NOT NULL,
    "countryCode" character(2) NOT NULL,
    "admin1Code" character varying(20),
    "admin2Code" character varying(80),
    "modificationDate" date NOT NULL,
    "admin1Name" character varying,
    "admin2Name" character varying,
    "alternateNames" character varying
);

CREATE TABLE public.naturalearth_countries (
    id integer NOT NULL,
    admin character varying(50) NOT NULL,
    admin_a3 character varying(3) NOT NULL,
    type character varying(50) NOT NULL,
    coordinates polygon NOT NULL
);
