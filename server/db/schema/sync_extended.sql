-- Code generated from owned frozen source database catalog. DO NOT EDIT.
-- 仅供sqlc分析：原审计列类型/可空性，不是迁移，禁止执行。

CREATE TABLE public."album_asset_audit" (
 "id" uuid NOT NULL,
 "albumId" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."album_audit" (
 "id" uuid NOT NULL,
 "albumId" uuid NOT NULL,
 "userId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."album_user_audit" (
 "id" uuid NOT NULL,
 "albumId" uuid NOT NULL,
 "userId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."asset_edit_audit" (
 "id" uuid NOT NULL,
 "editId" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."asset_face_audit" (
 "id" uuid NOT NULL,
 "assetFaceId" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."asset_metadata_audit" (
 "id" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "key" character varying NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."asset_ocr_audit" (
 "id" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."memory_asset_audit" (
 "id" uuid NOT NULL,
 "memoryId" uuid NOT NULL,
 "assetId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."memory_audit" (
 "id" uuid NOT NULL,
 "memoryId" uuid NOT NULL,
 "userId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."partner_audit" (
 "id" uuid NOT NULL,
 "sharedById" uuid NOT NULL,
 "sharedWithId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."person_audit" (
 "id" uuid NOT NULL,
 "ownerId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL,
 "personGroupId" uuid NOT NULL
);

CREATE TABLE public."stack_audit" (
 "id" uuid NOT NULL,
 "stackId" uuid NOT NULL,
 "userId" uuid NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);

CREATE TABLE public."user_metadata_audit" (
 "id" uuid NOT NULL,
 "userId" uuid NOT NULL,
 "key" character varying NOT NULL,
 "deletedAt" timestamp with time zone NOT NULL
);
