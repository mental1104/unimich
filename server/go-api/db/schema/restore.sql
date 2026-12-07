-- 仅描述现有 Kysely 账本供 sqlc 校验，不是数据库迁移或建表执行入口。
CREATE TABLE kysely_migrations(name varchar PRIMARY KEY,timestamp varchar NOT NULL);
