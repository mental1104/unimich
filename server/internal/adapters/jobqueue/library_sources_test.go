package jobqueue

import (
	"github.com/redis/go-redis/v9"
	"os"
	"testing"
)

func TestLibrarySourceSnapshot(t *testing.T) {
	if os.Getenv("UNIMICH_WATCH_VALKEY_TEST") != "isolated" {
		t.Skip("requires isolated local Valkey")
	}
	ctx := t.Context()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", DB: 14})
	defer client.Close()
	const prefix = "immich_bull:library:"
	const job = prefix + "watch-test"
	if n, err := client.DBSize(ctx).Result(); err != nil || n != 0 {
		t.Fatal("empty test database required", err)
	}
	defer client.Del(ctx, job, prefix+"active")
	if err := client.HSet(ctx, job, "ats", 1, "name", "LibrarySyncFiles", "data", `{"paths":["/sample.png"],"directoryWatch":{}}`).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.LPush(ctx, prefix+"active", "watch-test").Err(); err != nil {
		t.Fatal(err)
	}
	producer := WorkerLibraryProducer{client: client}
	reader := ManualJobs{client: client}
	if err := producer.ReportLibrarySources(ctx, "watch-test", []string{"internal"}); err != nil {
		t.Fatal(err)
	}
	jobs, err := reader.ActiveFileJobs(ctx, "watch")
	if err != nil || len(jobs) != 1 || len(jobs[0].LibrarySources) != 1 || jobs[0].LibrarySources[0] != "internal" {
		t.Fatal(jobs, err)
	}
	if err := client.HIncrBy(ctx, job, "ats", 1).Err(); err != nil {
		t.Fatal(err)
	}
	jobs, err = reader.ActiveFileJobs(ctx, "library")
	if err != nil || len(jobs) != 1 || len(jobs[0].LibrarySources) != 0 {
		t.Fatal(jobs, err)
	}
}
