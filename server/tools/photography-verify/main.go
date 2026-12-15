// 只读实库核验：继承运行环境的数据库配置，只输出计数、覆盖率、耗时和进程资源。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	ownerFile := flag.String("owner-file", "", "private owner UUID file")
	root := flag.String("index", "/photo-edit-workbench/.framing", "published photography directory")
	profile := flag.Bool("profile", false, "profile representative queries with process IO counters")
	flag.Parse()
	b, err := os.ReadFile(*ownerFile)
	if err != nil {
		return fmt.Errorf("owner file unavailable")
	}
	owner := strings.TrimSpace(string(b))
	if !domain.ValidSceneUUID(owner) {
		return fmt.Errorf("invalid owner file")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pc, err := pgxpool.ParseConfig("")
	if err != nil {
		return err
	}
	pc.ConnConfig.Host = cfg.DBHost
	pc.ConnConfig.Port = cfg.DBPort
	pc.ConnConfig.User = cfg.DBUser
	pc.ConnConfig.Password = cfg.DBPassword
	pc.ConnConfig.Database = cfg.DBName
	pc.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pc.ConnConfig.RuntimeParams["statement_timeout"] = "15000"
	pc.MaxConns = 1
	ctx := context.Background()
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return err
	}
	defer pool.Close()
	source := postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup)
	s := application.NewFraming(source, storage.NewFramingIndex(*root))
	actor := domain.Actor{User: domain.User{ID: owner}}
	gear, err := source.Gear(ctx, owner)
	if err != nil {
		return err
	}
	var baseline, valid int
	// 独立读取原始 EXIF，使用既有领域校验，不把无 EXIF/无效曝光的截图计入总体。
	baselineRows, err := pool.Query(ctx, `SELECT coalesce(ex."fNumber"::text,''),coalesce(ex."exposureTime",''),ex."focalLength",CASE WHEN nullif(btrim(ex.model),'') IS NOT NULL THEN btrim(concat_ws(' ',ex.make,ex.model)) ELSE '' END, coalesce(ex."lensModel",''),to_char(a."localDateTime",'YYYY-MM-DD') FROM asset a JOIN asset_exif ex ON ex."assetId"=a.id WHERE a."ownerId"=$1 AND a.type='IMAGE' AND a.visibility='timeline' AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"`, owner)
	if err != nil {
		return err
	}
	for baselineRows.Next() {
		var aperture, shutter, model, lens, day string
		var focal *float64
		if err = baselineRows.Scan(&aperture, &shutter, &focal, &model, &lens, &day); err != nil {
			baselineRows.Close()
			return err
		}
		matched := false
		for _, c := range gear.Cameras {
			if c.Model == model && (c.From == "" || day >= c.From) && (c.To == "" || day <= c.To) && !slices.Contains(c.Exclude, lens) {
				matched = true
			}
		}
		if matched && domain.HasCaptureExposure(aperture, shutter) {
			baseline++
			if focal != nil && *focal > 0 && !math.IsInf(*focal, 0) && !math.IsNaN(*focal) {
				valid++
			}
		}
	}
	err = baselineRows.Err()
	baselineRows.Close()
	if err != nil {
		return err
	}

	pairs := [][2]string{{"focal", ""}, {"focal", "subjectArea"}, {"focal", "shot"}, {"topic", "subjectX"}, {"rating", "thirds"}, {"year", "subjectX"}, {"brightness", ""}, {"ev", "bandMean"}, {"metering", "subjectDelta"}, {"iso", "light"}, {"equivalentFocal", ""}}
	if *profile {
		pairs = [][2]string{{"focal", ""}, {"focal", "subjectArea"}, {"brightness", ""}}
	}
	for _, pair := range pairs {
		q := ports.ResearchQuery{X: pair[0], Y: pair[1], Sort: "random", Seed: "readonly-verify", Limit: 48}
		start := time.Now()
		r, e := s.Research(ctx, actor, q)
		if e != nil {
			return fmt.Errorf("query %s x %s: %w", q.X, q.Y, e)
		}
		count := 0
		for _, c := range r.Cells {
			count += c.Count
		}
		if r.Total != baseline || count != r.Total {
			return fmt.Errorf("sample count mismatch")
		}
		if q.X == "focal" && q.Y == "" && r.Valid != valid {
			return fmt.Errorf("focal validity mismatch")
		}
		if len(r.Cells) > 0 {
			cell := r.Cells[len(r.Cells)/2]
			q.Selection = []ports.ResearchFilter{{Field: q.X, Bucket: cell.X}}
			if q.Y != "" {
				q.Selection = append(q.Selection, ports.ResearchFilter{Field: q.Y, Bucket: cell.Y})
			}
			drill, e := s.Research(ctx, actor, q)
			if e != nil {
				return fmt.Errorf("drilldown %s: %w", q.X, e)
			}
			if drill.Matched != cell.Count {
				return fmt.Errorf("drilldown count mismatch")
			}
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		json.NewEncoder(os.Stdout).Encode(map[string]any{"x": q.X, "y": q.Y, "samples": r.Total, "valid": r.Valid, "missingX": r.MissingX, "missingY": r.MissingY, "queryMs": r.ElapsedMS, "queryAndDrillMs": time.Since(start).Milliseconds(), "cells": len(r.Cells), "heapMiB": m.HeapAlloc >> 20})
	}
	r, err := s.Research(ctx, domain.Actor{User: domain.User{ID: "00000000-0000-4000-8000-999999999999"}}, ports.ResearchQuery{X: "focal", Sort: "asc", Limit: 48})
	if err != nil || r.Total != 0 || len(r.Photos) != 0 {
		return fmt.Errorf("account isolation failed")
	}
	ioCounters := map[string]int64{}
	if raw, e := os.ReadFile("/proc/self/io"); e == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if ok {
				n, e := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				if e == nil {
					ioCounters[k] = n
				}
			}
		}
	}
	var usage syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	json.NewEncoder(os.Stdout).Encode(map[string]any{"isolation": "passed", "inference": "no inference dependencies invoked", "writes": "none", "maxRssKiB": usage.Maxrss, "processIO": ioCounters, "userCPUSeconds": float64(usage.Utime.Sec) + float64(usage.Utime.Usec)/1e6, "systemCPUSeconds": float64(usage.Stime.Sec) + float64(usage.Stime.Usec)/1e6})
	return nil
}
