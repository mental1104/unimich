-- 仅供 sqlc 分析，来自原 person-group/person-user/face-search 表；不用于执行迁移。
CREATE TABLE public.person_group (
 id uuid DEFAULT public.uuid_generate_v4() NOT NULL,
 "clusterGroupId" uuid NOT NULL,
 "createdAt" timestamptz DEFAULT now() NOT NULL,
 "updatedAt" timestamptz DEFAULT now() NOT NULL,
 "createId" uuid DEFAULT public.immich_uuid_v7() NOT NULL,
 "updateId" uuid DEFAULT public.immich_uuid_v7() NOT NULL
);
CREATE TYPE public.person_user_role_enum AS ENUM ('read','write','admin');
CREATE TABLE public.person_user (
 "personGroupId" uuid NOT NULL,
 "sharedById" uuid NOT NULL,
 "sharedWithId" uuid NOT NULL,
 role public.person_user_role_enum NOT NULL,
 "createdAt" timestamptz DEFAULT now() NOT NULL,
 "updatedAt" timestamptz DEFAULT now() NOT NULL,
 "updateId" uuid DEFAULT public.immich_uuid_v7() NOT NULL
);
CREATE TABLE public.face_search (
 "faceId" uuid NOT NULL,
 embedding vector(512) NOT NULL
);
