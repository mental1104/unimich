package application

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerGeodataBootstrap 在原100锁内导入镜像公开地理资源，不能读取或修改用户照片元数据。
// store/files由角色借用；每次Initialize检查版本，失败不登记新的导入版本。
type WorkerGeodataBootstrap struct {
	store ports.WorkerGeodataBootstrapStore
	files ports.WorkerGeodataBootstrapFiles
}

// NewWorkerGeodataBootstrap 要求真实存储及资源文件端口；构造不访问数据库或磁盘。
func NewWorkerGeodataBootstrap(store ports.WorkerGeodataBootstrapStore, files ports.WorkerGeodataBootstrapFiles) (*WorkerGeodataBootstrap, error) {
	if store == nil || files == nil {
		return nil, errors.New("worker geodata bootstrap dependencies required")
	}
	return &WorkerGeodataBootstrap{store, files}, nil
}

// Initialize 在ctx下先刷新中文辅助目录，再按原版本决定是否并行导入城市/国界；等待双方结束才返回。
// 中文目录损坏沿原fallback清空辅助索引，城市/国界失败则阻止worker启动，不写成功版本。
func (s *WorkerGeodataBootstrap) Initialize(ctx context.Context) error {
	return s.store.WithWorkerGeodataImportLock(ctx, func(ctx context.Context) error {
		date, err := s.files.ReadWorkerGeodataResource(ctx, "geodata-date.txt")
		if err != nil {
			return err
		}
		if err = s.localized(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Error("Unable to import offline Chinese names; using original place names")
			if err = s.store.ClearWorkerGeodataLocalized(ctx); err != nil {
				return err
			}
		}
		previous, err := s.store.WorkerGeodataMetadata(ctx, "reverse-geocoding-state")
		if err != nil {
			return err
		}
		var state struct {
			LastUpdate string `json:"lastUpdate"`
		}
		if len(previous) > 0 {
			if err = json.Unmarshal(previous, &state); err != nil {
				return err
			}
		}
		if state.LastUpdate == string(date) {
			return nil
		}
		var citiesErr, countriesErr error
		var pending sync.WaitGroup
		pending.Add(2)
		// 与原Promise.all一样两条导入独立提交；即使一条失败也等另一条实际退出再释放锁。
		go func() { defer pending.Done(); citiesErr = s.cities(ctx) }()
		go func() { defer pending.Done(); countriesErr = s.countries(ctx) }()
		pending.Wait()
		if err = errors.Join(citiesErr, countriesErr); err != nil {
			return err
		}
		value, err := json.Marshal(map[string]string{"lastUpdate": string(date), "lastImportFileName": "cities500.txt"})
		if err != nil {
			return err
		}
		return s.store.SaveWorkerGeodataMetadata(ctx, "reverse-geocoding-state", value)
	})
}

// localized 核对原压缩catalog及三个基础文件的SHA256，只在内容改变时原子替换中文索引。
// ctx取消传播，缺文件/快照不匹配沿原语义清空辅助目录而不影响英文基础数据。
func (s *WorkerGeodataBootstrap) localized(ctx context.Context) error {
	content, err := s.files.ReadWorkerGeodataResource(ctx, "localized-zh.json.gz")
	if errors.Is(err, os.ErrNotExist) {
		return s.store.ClearWorkerGeodataLocalized(ctx)
	}
	if err != nil {
		return err
	}
	hash := sha256.Sum256(content)
	digest := hex.EncodeToString(hash[:])
	previous, err := s.store.WorkerGeodataMetadata(ctx, "fork-geodata-names")
	if err != nil {
		return err
	}
	reader, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		return err
	}
	raw, readErr := io.ReadAll(reader)
	err = errors.Join(readErr, reader.Close())
	if err != nil {
		return err
	}
	var catalog struct {
		Format    int                  `json:"format"`
		BaseFiles map[string]string    `json:"baseFiles"`
		Rows      []domain.GeodataName `json:"rows"`
	}
	if err = json.Unmarshal(raw, &catalog); err != nil {
		return err
	}
	if catalog.Format != 1 || len(catalog.Rows) == 0 {
		return errors.New("invalid localized geodata catalog")
	}
	for _, row := range catalog.Rows {
		if row.GeonameID < 1 || !strings.Contains("|country|state|city|", "|"+row.Kind+"|") || !strings.Contains("|global|country|state|none|", "|"+row.Scope+"|") || row.Aliases == nil {
			return errors.New("invalid localized geodata row")
		}
	}
	for _, name := range []string{"countryInfo.txt", "admin1CodesASCII.txt", "cities500.txt"} {
		data, err := s.files.ReadWorkerGeodataResource(ctx, name)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		if catalog.BaseFiles[name] != hex.EncodeToString(hash[:]) {
			return s.store.ClearWorkerGeodataLocalized(ctx)
		}
	}
	var state struct {
		SHA256 string `json:"sha256"`
	}
	if len(previous) > 0 {
		if err = json.Unmarshal(previous, &state); err != nil {
			return err
		}
	}
	if state.SHA256 == digest {
		return nil
	}
	return s.store.ReplaceWorkerGeodataLocalized(ctx, catalog.Rows, digest)
}

// admin 在ctx下按原tab分隔载入行政区英文名，后出现的重复键覆盖前项。
func (s *WorkerGeodataBootstrap) admin(ctx context.Context, name string) (map[string]string, error) {
	result := map[string]string{}
	for line, err := range s.files.WorkerGeodataResourceLines(ctx, name) {
		if err != nil {
			return nil, err
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			return nil, errors.New("invalid geodata administrative row")
		}
		result[fields[0]] = fields[1]
	}
	return result, nil
}

// cities 读取两个行政区表后以原5000行批次流式导入，保留PPLX/PPLH筛选和空行政区字段。
func (s *WorkerGeodataBootstrap) cities(ctx context.Context) error {
	admin1, err := s.admin(ctx, "admin1CodesASCII.txt")
	if err != nil {
		return err
	}
	admin2, err := s.admin(ctx, "admin2Codes.txt")
	if err != nil {
		return err
	}
	var batches iter.Seq2[[]ports.WorkerGeodataCity, error] = func(yield func([]ports.WorkerGeodataCity, error) bool) {
		rows := make([]ports.WorkerGeodataCity, 0, 5000)
		for line, err := range s.files.WorkerGeodataResourceLines(ctx, "cities500.txt") {
			if err != nil {
				yield(nil, err)
				return
			}
			fields := strings.Split(line, "\t")
			if len(fields) < 19 {
				yield(nil, errors.New("invalid geodata city row"))
				return
			}
			if (fields[7] == "PPLX" && fields[8] != "AU") || fields[7] == "PPLH" {
				continue
			}
			id, err := strconv.ParseInt(fields[0], 10, 32)
			if err != nil {
				yield(nil, err)
				return
			}
			lat, err := strconv.ParseFloat(fields[4], 64)
			if err != nil || math.IsNaN(lat) || math.IsInf(lat, 0) {
				yield(nil, errors.New("invalid geodata latitude"))
				return
			}
			lon, err := strconv.ParseFloat(fields[5], 64)
			if err != nil || math.IsNaN(lon) || math.IsInf(lon, 0) {
				yield(nil, errors.New("invalid geodata longitude"))
				return
			}
			row := ports.WorkerGeodataCity{ID: id, Name: fields[1], AlternateNames: fields[3], Latitude: lat, Longitude: lon, CountryCode: fields[8], Admin1Code: fields[10], Admin2Code: fields[11], ModificationDate: fields[18]}
			if value, ok := admin1[fields[8]+"."+fields[10]]; ok {
				row.Admin1Name = &value
			}
			if value, ok := admin2[fields[8]+"."+fields[10]+"."+fields[11]]; ok {
				row.Admin2Name = &value
			}
			rows = append(rows, row)
			if len(rows) == 5000 {
				if !yield(rows, nil) {
					return
				}
				rows = make([]ports.WorkerGeodataCity, 0, 5000)
			}
		}
		if len(rows) > 0 {
			yield(rows, nil)
		}
	}
	return s.store.ImportWorkerGeodataCities(ctx, batches)
}

// countries 将原GeoJSON外环转换为相同PostgreSQL polygon文本，MultiPolygon每块取首环，Polygon只取首环。
// 无效FeatureCollection沿原实现记录并跳过国界导入；语法/坐标错误阻止登记版本。
func (s *WorkerGeodataBootstrap) countries(ctx context.Context) error {
	raw, err := s.files.ReadWorkerGeodataResource(ctx, "ne_10m_admin_0_countries.geojson")
	if err != nil {
		return err
	}
	var source struct {
		Type     string
		Features []struct {
			Properties struct {
				Admin  string `json:"ADMIN"`
				Alpha3 string `json:"ADM0_A3"`
				Type   string `json:"TYPE"`
			}
			Geometry struct {
				Type        string
				Coordinates json.RawMessage
			}
		}
	}
	if err = json.Unmarshal(raw, &source); err != nil {
		return err
	}
	if source.Type != "FeatureCollection" || source.Features == nil {
		slog.Error("Invalid GeoJSON FeatureCollection")
		return nil
	}
	rows := []ports.WorkerGeodataCountry{}
	for _, feature := range source.Features {
		var polygons [][][][]float64
		if feature.Geometry.Type == "MultiPolygon" {
			if err = json.Unmarshal(feature.Geometry.Coordinates, &polygons); err != nil {
				return err
			}
		} else {
			var polygon [][][]float64
			if err = json.Unmarshal(feature.Geometry.Coordinates, &polygon); err != nil {
				return err
			}
			polygons = [][][][]float64{polygon}
		}
		for _, polygon := range polygons {
			if len(polygon) == 0 {
				return errors.New("invalid geodata polygon")
			}
			points := make([]string, 0, len(polygon[0]))
			for _, point := range polygon[0] {
				if len(point) < 2 {
					return errors.New("invalid geodata point")
				}
				points = append(points, "("+strconv.FormatFloat(point[0], 'f', -1, 64)+","+strconv.FormatFloat(point[1], 'f', -1, 64)+")")
			}
			rows = append(rows, ports.WorkerGeodataCountry{Admin: feature.Properties.Admin, Alpha3: feature.Properties.Alpha3, Type: feature.Properties.Type, Coordinates: "(" + strings.Join(points, ", ") + ")"})
		}
	}
	return s.store.ImportWorkerGeodataCountries(ctx, rows)
}
