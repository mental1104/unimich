//go:build !linux

package storage

import "time"

// workerMetadataBirthTime 在未提供平台出生时间适配时保持缺失，不将ctime当作原片创建日期。
func workerMetadataBirthTime(path string) time.Time { return time.Time{} }
