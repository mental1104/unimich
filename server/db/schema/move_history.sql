-- 来自 MoveTable，仅供 sqlc 分析；不在 Go worker 启动时执行 DDL。
CREATE TABLE public.move_history(id uuid PRIMARY KEY,"entityId" uuid NOT NULL,"pathType" varchar NOT NULL,"oldPath" varchar NOT NULL,"newPath" varchar NOT NULL);
