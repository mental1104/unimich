-- 原1777654048096迁移的只读sqlc描述；不作为运行时DDL，不新建生产表。
CREATE TABLE asset_audio("assetId" uuid NOT NULL,bitrate integer NOT NULL,index smallint NOT NULL,profile smallint,"codecName" text NOT NULL);
