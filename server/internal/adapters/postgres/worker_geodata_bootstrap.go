package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerGeodataBootstrapStore 借用pool，100会话锁独占一次公开资源导入；城市/国界使用独立连接并行。
// 不访问asset表，表替换/批次/索引与原导入提交边界一致，失败不能假装整轮事务已回滚。
type WorkerGeodataBootstrapStore struct{ pool *pgxpool.Pool }

// NewWorkerGeodataBootstrapStore 借用pool，不获取连接；完整角色至少为领导锁和两条导入预留三个连接。
func NewWorkerGeodataBootstrapStore(pool *pgxpool.Pool) *WorkerGeodataBootstrapStore {
	return &WorkerGeodataBootstrapStore{pool}
}

// WithWorkerGeodataImportLock 在ctx下串行导入，action可以并行使用pool；锁不明确时关闭专属会话。
func (s *WorkerGeodataBootstrapStore) WithWorkerGeodataImportLock(ctx context.Context, action func(context.Context) error) (err error) {
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	locked := false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if locked {
			var released bool
			e := connection.QueryRow(cleanup, "SELECT pg_advisory_unlock(100)").Scan(&released)
			if e == nil && released {
				connection.Release()
				return
			}
			if e == nil {
				e = errors.New("worker geodata lock lost")
			}
			err = errors.Join(err, e)
		}
		err = errors.Join(err, connection.Hijack().Close(cleanup))
	}()
	if _, err = connection.Exec(ctx, "SELECT pg_advisory_lock(100)"); err != nil {
		return err
	}
	locked = true
	return action(ctx)
}

// WorkerGeodataMetadata 在ctx下读取原系统版本JSON；不存在返回nil，不虚构成功导入标记。
func (s *WorkerGeodataBootstrapStore) WorkerGeodataMetadata(ctx context.Context, key string) (json.RawMessage, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM system_metadata WHERE key=$1", key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return json.RawMessage(raw), err
}

// SaveWorkerGeodataMetadata 在ctx下独立提交原导入版本，只有两个基础导入成功才由应用层调用。
func (s *WorkerGeodataBootstrapStore) SaveWorkerGeodataMetadata(ctx context.Context, key string, value json.RawMessage) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO system_metadata (key,value) VALUES ($1,$2::jsonb) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, key, []byte(value))
	return err
}

// ClearWorkerGeodataLocalized 沿原先清辅助行再删版本的独立提交，不影响基础地名或照片位置。
func (s *WorkerGeodataBootstrapStore) ClearWorkerGeodataLocalized(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM fork_geodata_name"); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "DELETE FROM system_metadata WHERE key='fork-geodata-names'")
	return err
}

// ReplaceWorkerGeodataLocalized 在一个事务内按原1000行批次替换中文辅助目录并保存hash/count。
// rows为已校验公开catalog，digest为压缩文件SHA256；失败回滚本事务，不覆盖照片元数据。
func (s *WorkerGeodataBootstrapStore) ReplaceWorkerGeodataLocalized(ctx context.Context, rows []domain.GeodataName, digest string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackWorkerGeodata(tx)
	if _, err = tx.Exec(ctx, "DELETE FROM fork_geodata_name"); err != nil {
		return err
	}
	for offset := 0; offset < len(rows); offset += 1000 {
		raw, err := json.Marshal(rows[offset:min(offset+1000, len(rows))])
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO fork_geodata_name ("geonameId",kind,scope,name,country,state,"localizedName",aliases)
SELECT "geonameId",kind,scope,name,country,state,"localizedName",aliases FROM jsonb_to_recordset($1::jsonb) AS x("geonameId" integer,kind text,scope text,name text,country text,state text,"localizedName" text,aliases text[])`, raw)
		if err != nil {
			return err
		}
	}
	value, err := json.Marshal(map[string]any{"sha256": digest, "count": len(rows)})
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO system_metadata(key,value) VALUES ('fork-geodata-names',$1::jsonb) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, value); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// rollbackWorkerGeodata 用独立有界ctx回收未提交事务，已提交事务返回的ErrTxClosed无需再处理。
func rollbackWorkerGeodata(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

// replaceTable 在ctx下执行固定DDL表替换事务；sql仅来自本文件常量，不接受用户表名或SQL。
func (s *WorkerGeodataBootstrapStore) replaceTable(ctx context.Context, sql string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackWorkerGeodata(tx)
	if _, err = tx.Exec(ctx, sql); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ImportWorkerGeodataCities 保留原临时表替换→earthcoord索引→独立批次→其余索引的提交边界。
// batches仅读公开文件；较晚批次失败时先前批次仍存在，应用层不得登记新版导入成功。
func (s *WorkerGeodataBootstrapStore) ImportWorkerGeodataCities(ctx context.Context, batches iter.Seq2[[]ports.WorkerGeodataCity, error]) error {
	if _, err := s.pool.Exec(ctx, "DROP TABLE IF EXISTS geodata_places_tmp"); err != nil {
		return err
	}
	if err := s.replaceTable(ctx, `CREATE TABLE geodata_places_tmp (LIKE geodata_places INCLUDING ALL EXCLUDING INDEXES);
DROP TABLE geodata_places; ALTER TABLE geodata_places_tmp RENAME TO geodata_places`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `CREATE INDEX "IDX_geodata_gist_earthcoord" ON geodata_places USING gist (ll_to_earth_public(latitude,longitude))`); err != nil {
		return err
	}
	for rows, err := range batches {
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			continue
		}
		raw, err := json.Marshal(rows)
		if err != nil {
			return err
		}
		_, err = s.pool.Exec(ctx, `INSERT INTO geodata_places(id,name,"alternateNames",latitude,longitude,"countryCode","admin1Code","admin2Code","modificationDate","admin1Name","admin2Name")
SELECT id,name,"alternateNames",latitude,longitude,"countryCode","admin1Code","admin2Code","modificationDate"::date,"admin1Name","admin2Name"
FROM jsonb_to_recordset($1::jsonb) AS x(id integer,name text,"alternateNames" text,latitude double precision,longitude double precision,"countryCode" text,"admin1Code" text,"admin2Code" text,"modificationDate" text,"admin1Name" text,"admin2Name" text)`, raw)
		if err != nil {
			return err
		}
	}
	// 与原Promise.all的五个独立DDL相同，全部执行并等待结果；不包成失败时回滚整组的事务。
	statements := []string{
		`ALTER TABLE geodata_places ADD PRIMARY KEY(id) WITH (FILLFACTOR=100)`,
		`CREATE INDEX idx_geodata_places_alternate_names ON geodata_places USING gin (f_unaccent("alternateNames") gin_trgm_ops)`,
		`CREATE INDEX idx_geodata_places_name ON geodata_places USING gin (f_unaccent(name) gin_trgm_ops)`,
		`CREATE INDEX idx_geodata_places_admin1_name ON geodata_places USING gin (f_unaccent("admin1Name") gin_trgm_ops)`,
		`CREATE INDEX idx_geodata_places_admin2_name ON geodata_places USING gin (f_unaccent("admin2Name") gin_trgm_ops)`,
	}
	done := make(chan error, len(statements))
	for _, statement := range statements {
		go func() { _, err := s.pool.Exec(ctx, statement); done <- err }()
	}
	var result error
	for range statements {
		result = errors.Join(result, <-done)
	}
	return result
}

// ImportWorkerGeodataCountries 沿原先事务替换国界表、再整批插入、最后建主键，不合并事务边界。
func (s *WorkerGeodataBootstrapStore) ImportWorkerGeodataCountries(ctx context.Context, rows []ports.WorkerGeodataCountry) error {
	if err := s.replaceTable(ctx, `CREATE TABLE naturalearth_countries_tmp (LIKE naturalearth_countries INCLUDING ALL EXCLUDING INDEXES);
DROP TABLE naturalearth_countries; ALTER TABLE naturalearth_countries_tmp RENAME TO naturalearth_countries`); err != nil {
		return err
	}
	if len(rows) == 0 {
		return errors.New("empty geodata country import")
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO naturalearth_countries(admin,admin_a3,type,coordinates)
SELECT admin,admin_a3,type,coordinates::polygon FROM jsonb_to_recordset($1::jsonb) AS x(admin text,admin_a3 text,type text,coordinates text)`, raw); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, "ALTER TABLE naturalearth_countries ADD PRIMARY KEY(id) WITH (FILLFACTOR=100)")
	return err
}

var _ ports.WorkerGeodataBootstrapStore = (*WorkerGeodataBootstrapStore)(nil)
