package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerMemoryGenerate 生成往年今日与生日回忆；不启动 cron，不接管尚未装配的混合队列。
// store/clock 由角色注入；random 仅用于原 lodash shuffle，nil 使用独立并发安全随机源。
type WorkerMemoryGenerate struct {
	store       ports.WorkerMemoryGenerationStore
	clock       func() time.Time
	random      func() float64
	randomMutex sync.Mutex
}

// NewWorkerMemoryGenerate 借用 store 与 clock；random 应返回 [0,1)，测试可注入固定源。
// 构造不读数据库或启动任务，所有副作用仅发生在 HandleWorkerJob。
func NewWorkerMemoryGenerate(store ports.WorkerMemoryGenerationStore, clock func() time.Time, random func() float64) *WorkerMemoryGenerate {
	if random == nil {
		random = rand.Float64
	}
	return &WorkerMemoryGenerate{store: store, clock: clock, random: random}
}

// HandleWorkerJob 仅接受 backgroundTask/MemoryGenerate，先读用户后取原 777 锁。
// 每日普通错误仍推进进度，ctx 取消立即停止后续阶段；返回原 void 结果而非 success 字符串。
func (s *WorkerMemoryGenerate) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "MemoryGenerate" {
		return "", errors.New("unsupported worker memory generation job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	owners, err := s.store.WorkerMemoryOwners(ctx)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	err = s.store.WithWorkerMemoryGenerationLock(ctx, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := s.store.ReadWorkerMemoryState(ctx)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := workerMemoryStateProperties(raw)
		if err != nil {
			return err
		}
		now := s.clock().UTC().Truncate(time.Millisecond)
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -3)
		last, valid := start, true
		if domain.JSONTruthy(state["lastOnThisDayDate"]) {
			last, valid = workerVersionLastCheck(state["lastOnThisDayDate"], now)
		}
		// 原代码只读取一次进度快照；首次默认 last=start，因此实际跳过最早一天。
		for i := 0; i <= 6; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			target := start.AddDate(0, 0, i)
			if valid && !last.Before(target) {
				continue
			}
			slog.Info("Creating memories", "target", target.Format(time.RFC3339))
			err := s.generateDay(ctx, owners, target)
			if err := ctx.Err(); err != nil {
				return err
			}
			if err != nil {
				slog.Error("Failed to create memories", "target", target.Format(time.RFC3339), "error", err)
			}
			// 即使某个用户失败也写进度，不删除其他已提交记忆；写进度失败则向外抛错。
			stamp, _ := json.Marshal(target.Format("2006-01-02T15:04:05.000Z"))
			state["lastOnThisDayDate"] = stamp
			encoded, err := json.Marshal(state)
			if err != nil {
				return err
			}
			if err := s.store.SaveWorkerMemoryState(ctx, encoded); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	return "", err
}

// workerMemoryStateProperties 将原 JSON 状态展开为独立属性，保留 JS object spread 的对象/数组/UTF-16 字符串语义。
// raw 缺失/null/标量产生空对象，非法 JSON 返回错误；返回值可由当前用例私有修改。
func workerMemoryStateProperties(raw json.RawMessage) (map[string]json.RawMessage, error) {
	properties := make(map[string]json.RawMessage)
	if len(raw) == 0 {
		return properties, nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	switch value := value.(type) {
	case map[string]any:
		if err := json.Unmarshal(raw, &properties); err != nil {
			return nil, err
		}
	case []any:
		var items []json.RawMessage
		_ = json.Unmarshal(raw, &items)
		for i, item := range items {
			properties[strconv.Itoa(i)] = item
		}
	case string:
		for i, unit := range utf16.Encode([]rune(value)) {
			properties[strconv.Itoa(i)] = json.RawMessage(fmt.Sprintf(`"\u%04x"`, unit))
		}
	}
	return properties, nil
}

// workerMemoryParallel 并发执行 count 个独立任务；run 接收稳定索引，普通错误不取消同批任务。
// ctx 停止新任务，全部已启动操作收束后才返回首个错误，防止释放锁后仍有后台写入。
func workerMemoryParallel(ctx context.Context, count int, run func(int) error) error {
	var group sync.WaitGroup
	var mutex sync.Mutex
	var first error
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			break
		}
		group.Add(1)
		go func(index int) {
			defer group.Done()
			if err := ctx.Err(); err != nil {
				return
			}
			if err := run(index); err != nil {
				mutex.Lock()
				if first == nil {
					first = err
				}
				mutex.Unlock()
			}
		}(i)
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	return first
}

// generateDay 为 owners 快照并发启动两种 target 日期的回忆；失败不影响其他用户或另一类型的提交。
func (s *WorkerMemoryGenerate) generateDay(ctx context.Context, owners []string, target time.Time) error {
	return workerMemoryParallel(ctx, len(owners)*2, func(i int) error {
		if i%2 == 0 {
			return s.onThisDay(ctx, owners[i/2], target)
		}
		return s.birthday(ctx, owners[i/2], target)
	})
}

// workerMemoryDate 将 target 的 UTC 年替换为 year，并沿用 Luxon 对闰日的月底夹取而非 Go 的三月滚动。
func workerMemoryDate(target time.Time, year int) time.Time {
	day := min(target.Day(), time.Date(year, target.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day())
	return time.Date(year, target.Month(), day, 0, 0, 0, 0, time.UTC)
}

// workerMemoryUnique 按原 Set 顺序去重 ids，返回新切片，不按字符串排序。
func workerMemoryUnique(ids []string) []string {
	result := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			result = append(result, id)
		}
	}
	return result
}

// onThisDay 为 owner/target 的每个历史年份创建独立记忆；SQL 的闰日错误原样交给每日 catch。
func (s *WorkerMemoryGenerate) onThisDay(ctx context.Context, owner string, target time.Time) error {
	years, err := s.store.WorkerOnThisDayAssets(ctx, owner, target)
	if err != nil {
		return err
	}
	return workerMemoryParallel(ctx, len(years), func(i int) error {
		show, hide := target, target.AddDate(0, 0, 1).Add(-time.Millisecond)
		return s.store.CreateWorkerMemory(ctx, owner, domain.MemoryCreate{Type: "on_this_day", Data: domain.MemoryData{Year: years[i].Year}, MemoryAt: workerMemoryDate(target, years[i].Year), ShowAt: &show, HideAt: &hide, AssetIDs: workerMemoryUnique(years[i].AssetIDs)})
	})
}

// birthday 为 owner/target 查出的每个人创建回忆；无历史生日照片时跳过，不创建空回忆。
func (s *WorkerMemoryGenerate) birthday(ctx context.Context, owner string, target time.Time) error {
	people, err := s.store.WorkerBirthdayPeople(ctx, owner, target)
	if err != nil {
		return err
	}
	return workerMemoryParallel(ctx, len(people), func(i int) error {
		person := people[i]
		ids, err := s.birthdayAssets(ctx, owner, person, target)
		if err != nil || len(ids) == 0 {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		show, hide := target.AddDate(0, 0, -3), target.AddDate(0, 0, 1).Add(-time.Millisecond)
		return s.store.CreateWorkerMemory(ctx, owner, domain.MemoryCreate{Type: "birthday", Data: domain.MemoryData{Year: person.BirthDate.Year(), PersonID: &person.GroupID, PersonName: &person.Name}, MemoryAt: target, ShowAt: &show, HideAt: &hide, AssetIDs: workerMemoryUnique(ids)})
	})
}

// birthdayAssets 先按年份分配 25 张总预算；超过 25 年时执行完整 lodash shuffle 后取前 25 年降序。
// ctx 控制所有查询；普通失败收束整批后返回，无失败则按年份顺序展平，不修改仓储返回的年份切片。
func (s *WorkerMemoryGenerate) birthdayAssets(ctx context.Context, owner string, person ports.WorkerMemoryBirthday, target time.Time) ([]string, error) {
	years, err := s.store.WorkerBirthdayYears(ctx, owner, person.GroupID, person.BirthDate, target)
	if err != nil || len(years) == 0 {
		return nil, err
	}
	years = slices.Clone(years)
	limit := min(5, 25/len(years))
	if len(years) > 25 {
		if err := s.shuffleBirthdayYears(ctx, years); err != nil {
			return nil, err
		}
		years = years[:25]
		slices.SortFunc(years, func(a, b int) int { return b - a })
		limit = 1
	}
	assets := make([][]string, len(years))
	err = workerMemoryParallel(ctx, len(years), func(i int) error {
		// 仓储用 make_date，真实生日年月日必须保留；不对非法日期在此夹取。
		date := time.Date(years[i], person.BirthDate.Month(), person.BirthDate.Day(), 0, 0, 0, 0, time.UTC)
		if date.Month() != person.BirthDate.Month() {
			return errors.New("invalid worker birthday date")
		}
		var err error
		assets[i], err = s.store.WorkerBirthdayAssets(ctx, owner, person.GroupID, date, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	var result []string
	for _, ids := range assets {
		result = append(result, ids...)
	}
	return result, nil
}

// shuffleBirthdayYears 在 ctx 下原地洗牌已私有复制的 years，包括最后一次随机抽取。
// 原 JS 同步循环不会与另一人物交错抽取；实例内串行保护完整循环，也允许注入普通有状态随机源。
func (s *WorkerMemoryGenerate) shuffleBirthdayYears(ctx context.Context, years []int) error {
	s.randomMutex.Lock()
	defer s.randomMutex.Unlock()
	for i := range years {
		if err := ctx.Err(); err != nil {
			return err
		}
		value := s.random()
		if value < 0 || value >= 1 || value != value {
			return errors.New("invalid worker memory random value")
		}
		j := i + int(value*float64(len(years)-i))
		years[i], years[j] = years[j], years[i]
	}
	return nil
}
