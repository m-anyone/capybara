package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

	"capybara/internal/tasks"
)

type dispatchResult struct {
	Run     *tasks.Run `json:"run,omitempty"`
	Failure string     `json:"failure,omitempty"`
}

// 服务与独立执行器仅交换启动回执. 标准输出不承载脚本内容或脚本输出.
func (m *TaskManager) Start(ctx context.Context, id, revision string) (tasks.Run, error) {
	if !tasks.ValidID(id) || !tasks.ValidRevision(revision) {
		return tasks.Run{}, ErrTaskInvalid
	}
	if err := m.Recover(ctx); err != nil {
		return tasks.Run{}, errors.Join(ErrTaskPending, err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return tasks.Run{}, err
	}
	defer reader.Close()
	cmd := exec.Command("/proc/self/exe", "run-task", "manual", id, revision)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = writer
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return tasks.Run{}, err
	}
	go cmd.Wait()
	_ = reader.SetReadDeadline(time.Now().Add(10 * time.Second))
	var result dispatchResult
	if err = json.NewDecoder(io.LimitReader(reader, 4096)).Decode(&result); err != nil {
		return tasks.Run{}, err
	}
	if result.Run != nil && result.Run.TaskID == id {
		return *result.Run, nil
	}
	switch result.Failure {
	case "changed":
		return tasks.Run{}, ErrTaskChanged
	case "busy":
		return tasks.Run{}, tasks.ErrBusy
	case "conflict":
		return tasks.Run{}, ErrCronConflict
	case "missing":
		return tasks.Run{}, ErrCronMissing
	}
	return tasks.Run{}, errUnavailable
}

// run-task 是无服务依赖的执行入口. 对过期的 cron 派发和过期的手动确认使用相同的版本校验.
func (m *TaskManager) Dispatch(trigger, id, revision string, ack io.Writer) error {
	if trigger != "scheduled" && trigger != "manual" || !tasks.ValidID(id) || !tasks.ValidRevision(revision) {
		return ErrTaskInvalid
	}
	started := false
	err := m.execute(trigger, id, revision, func(r tasks.Run) error {
		started = true
		if trigger == "manual" {
			return json.NewEncoder(ack).Encode(dispatchResult{Run: &r})
		}
		return nil
	})
	if trigger == "manual" && !started {
		reason := "failed"
		switch {
		case errors.Is(err, ErrTaskChanged):
			reason = "changed"
		case errors.Is(err, tasks.ErrBusy):
			reason = "busy"
		case errors.Is(err, ErrCronConflict):
			reason = "conflict"
		case errors.Is(err, ErrCronMissing):
			reason = "missing"
		}
		_ = json.NewEncoder(ack).Encode(dispatchResult{Failure: reason})
	}
	return err
}

func (m *TaskManager) execute(trigger, id, revision string, started func(tasks.Run) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	h, release, err := m.acquire(ctx, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	unlock := sync.OnceFunc(release)
	defer unlock()
	e, err := m.readEntry(h.Dir, id)
	if err != nil {
		return err
	}
	if e.Revision != revision || trigger == "scheduled" && !scheduledTask(e.Task) {
		return ErrTaskChanged
	}
	if trigger == "manual" && !slices.Contains(m.interpreters(), e.Interpreter) {
		return ErrCronMissing
	}
	// 登记持久化后释放配置锁. 脚本执行期间只占用属于该任务的运行锁.
	return h.Execute(e.Task, trigger, func(r tasks.Run) error {
		unlock()
		return started(r)
	})
}
