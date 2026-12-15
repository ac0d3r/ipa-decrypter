package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ac0d3r/ipa-decrypter/internal/config"
	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/ipatool"
	"github.com/ac0d3r/ipa-decrypter/internal/logger"
	"github.com/ac0d3r/ipa-decrypter/third-party/fairplay"
)

const (
	maxTaskLogs     = 200
	downloadTimeout = 30 * time.Minute
)

var (
	taskLog             = logger.WithComponent("task")
	ErrTaskNotDeletable = errors.New("only completed or failed tasks can be deleted")
)

type TaskService struct {
	cfg       config.Config
	db        *db.DB
	accounts  *AccountService
	requestMu sync.Mutex    // serializes Request and Delete
	running   sync.Map      // task ID -> struct{} from start until run returns
	slots     chan struct{} // one token per concurrently executing task
}

func NewTaskService(cfg config.Config, database *db.DB, accounts *AccountService) *TaskService {
	return &TaskService{
		cfg:      cfg,
		db:       database,
		accounts: accounts,
		slots:    make(chan struct{}, max(cfg.MaxConcurrentTasks, 1)),
	}
}

type TaskRequestInput struct {
	BundleID          string `json:"bundle_id"`
	AppName           string `json:"app_name"`
	Region            string `json:"region"`
	ExternalVersionID string `json:"external_version_id"`
	DisplayVersion    string `json:"display_version"`
	IconURL           string `json:"icon_url"`
	AppID             int64  `json:"app_id"`
}

type RegionInfo struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

func (s *TaskService) List() ([]db.Task, error) {
	return s.db.ListTasks()
}

func (s *TaskService) Get(id string) (db.Task, error) {
	return s.db.GetTask(id)
}

func (s *TaskService) Delete(id string) error {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()

	task, err := s.db.GetTask(id)
	if err != nil {
		return err
	}
	if !task.Finished() {
		return ErrTaskNotDeletable
	}
	removeFile(task.OutputPath)
	removeFile(task.EncryptedPath)
	if err := s.db.DeleteTask(id); err != nil {
		return err
	}
	taskLog.WithFields(map[string]any{
		"task_id":   task.ID,
		"bundle_id": task.BundleID,
	}).Info("task deleted")
	return nil
}

func removeFile(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		taskLog.WithFields(map[string]any{"path": path, "error": err.Error()}).Warn("failed to remove task file")
	}
}

func (s *TaskService) Queue() ([]db.Task, error) {
	return s.db.ListActiveTasks()
}

func (s *TaskService) Cache(limit int) ([]db.Task, error) {
	return s.db.ListCompletedTasks(limit)
}

// CachedByBundles groups completed tasks by bundle ID, keeping the newest
// task for each version.
func (s *TaskService) CachedByBundles(region string, bundleIDs []string) (map[string][]db.Task, error) {
	tasks, err := s.db.ListCompletedTasksForBundles(region, bundleIDs)
	if err != nil {
		return nil, err
	}
	type bundleVersion struct{ bundle, version string }
	out := make(map[string][]db.Task)
	seen := make(map[bundleVersion]struct{})
	for i := range tasks {
		t := &tasks[i]
		k := bundleVersion{t.BundleID, firstNonEmpty(t.DisplayVersion, t.ExternalVersionID, t.ID)}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out[t.BundleID] = append(out[t.BundleID], *t)
	}
	return out, nil
}

// Regions lists the regions that have at least one logged-in account.
func (s *TaskService) Regions() ([]RegionInfo, error) {
	accounts, err := s.accounts.List()
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	out := []RegionInfo{}
	for i := range accounts {
		a := &accounts[i]
		if a.Status != db.AccountLoggedIn || a.Region == "" {
			continue
		}
		code := strings.ToLower(a.Region)
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, RegionInfo{Code: code, Label: strings.ToUpper(code)})
	}
	return out, nil
}

// Request returns a task for the given app version, reusing an active or
// completed one, retrying a failed one whose encrypted IPA is still on
// disk, or queuing a new one.
func (s *TaskService) Request(in TaskRequestInput) (db.Task, error) {
	in.BundleID = strings.TrimSpace(in.BundleID)
	in.Region = strings.ToLower(strings.TrimSpace(in.Region))
	in.ExternalVersionID = strings.TrimSpace(in.ExternalVersionID)
	in.DisplayVersion = strings.TrimSpace(in.DisplayVersion)
	in.IconURL = strings.TrimSpace(in.IconURL)
	in.AppName = firstNonEmpty(in.AppName, in.BundleID)
	if in.BundleID == "" {
		return db.Task{}, errors.New("bundle_id required")
	}
	if in.Region == "" {
		return db.Task{}, errors.New("region required")
	}

	s.requestMu.Lock()
	defer s.requestMu.Unlock()

	log := taskLog.WithFields(map[string]any{"bundle_id": in.BundleID, "region": in.Region})

	active, err := s.db.ListActiveTasks()
	if err != nil {
		return db.Task{}, err
	}
	for i := range active {
		t := &active[i]
		if t.BundleID == in.BundleID && t.Region == in.Region && t.ExternalVersionID == in.ExternalVersionID {
			log.WithField("task_id", t.ID).Info("reusing active task")
			s.start(t.ID)
			return *t, nil
		}
	}

	if t, ok := s.findReusableCompleted(in); ok {
		log.WithField("task_id", t.ID).Info("reusing completed task")
		return t, nil
	}

	if t, ok := s.findReusableFailed(in); ok {
		if _, running := s.running.Load(t.ID); running {
			return t, nil
		}
		if err := s.prepareRetry(&t, in); err != nil {
			return db.Task{}, err
		}
		log.WithFields(map[string]any{"task_id": t.ID, "path": t.EncryptedPath}).
			Info("retrying failed task with existing encrypted ipa")
		s.start(t.ID)
		return t, nil
	}

	acc, err := s.accounts.pickLoggedIn(in.Region, true)
	if err != nil {
		return db.Task{}, err
	}
	task := db.Task{
		ID:                uuid.NewString(),
		BundleID:          in.BundleID,
		AppName:           in.AppName,
		Region:            in.Region,
		ExternalVersionID: in.ExternalVersionID,
		DisplayVersion:    in.DisplayVersion,
		IconURL:           in.IconURL,
		AppID:             in.AppID,
		Status:            db.TaskQueued,
		AccountID:         acc.ID,
	}
	addLog(&task, "Task queued")
	if err := s.db.CreateTask(&task); err != nil {
		return db.Task{}, err
	}
	log.WithFields(map[string]any{
		"task_id":    task.ID,
		"account_id": task.AccountID,
		"version":    task.ExternalVersionID,
	}).Info("task created")
	s.start(task.ID)
	return task, nil
}

// RecoverInterrupted handles tasks left active by a previous shutdown:
// queued tasks never started and are queued again; tasks cut off mid-run
// are failed, keeping any encrypted IPA on disk so a retry can reuse it.
func (s *TaskService) RecoverInterrupted() {
	tasks, err := s.db.ListActiveTasks()
	if err != nil {
		taskLog.WithField("error", err.Error()).Warn("failed to list interrupted tasks")
		return
	}
	var requeued, failed int
	for i := range tasks {
		if tasks[i].Status == db.TaskQueued {
			s.start(tasks[i].ID)
			requeued++
			continue
		}
		s.fail(&tasks[i], "interrupted by server restart")
		failed++
	}
	if len(tasks) > 0 {
		taskLog.WithFields(map[string]any{"requeued": requeued, "failed": failed}).Info("recovered interrupted tasks")
	}
}

// start runs the task pipeline in the background unless it is already
// running or waiting. At most cap(s.slots) pipelines execute at once; the
// others stay queued, and since Go wakes blocked channel senders in FIFO
// order they start in the order they were requested.
func (s *TaskService) start(id string) {
	if _, loaded := s.running.LoadOrStore(id, struct{}{}); loaded {
		return
	}
	go func() {
		defer s.running.Delete(id)
		s.slots <- struct{}{}
		defer func() { <-s.slots }()
		s.run(id)
	}()
}

func (s *TaskService) run(id string) {
	defer func() {
		if rec := recover(); rec != nil {
			taskLog.WithFields(map[string]any{"task_id": id, "panic": rec}).Error("task pipeline panicked")
			if t, err := s.db.GetTask(id); err == nil && !t.Finished() {
				s.fail(&t, fmt.Sprintf("pipeline panicked: %v", rec))
			}
		}
	}()

	task, err := s.db.GetTask(id)
	if err != nil {
		return
	}
	taskLog.WithFields(map[string]any{
		"task_id":   task.ID,
		"bundle_id": task.BundleID,
		"region":    task.Region,
	}).Info("task pipeline started")

	if fileReady(task.EncryptedPath) {
		addLog(&task, "Reusing encrypted IPA, skipping download")
	} else {
		addLog(&task, "Starting download")
		s.setStatus(&task, db.TaskDownloading)
		if err := s.download(&task); err != nil {
			s.fail(&task, err.Error())
			return
		}
	}

	addLog(&task, "Starting decryption")
	s.setStatus(&task, db.TaskDecrypting)
	output, err := s.decrypt(&task)
	if err != nil {
		s.fail(&task, err.Error())
		return
	}

	task.OutputPath = output
	if st, err := os.Stat(output); err == nil {
		task.SizeBytes = st.Size()
	}
	if task.EncryptedPath != "" {
		if err := os.Remove(task.EncryptedPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			taskLog.WithFields(map[string]any{"task_id": task.ID, "path": task.EncryptedPath, "error": err.Error()}).
				Warn("failed to remove encrypted ipa")
		} else {
			task.EncryptedPath = ""
			addLog(&task, "Removed encrypted IPA")
		}
	}
	task.Error = ""
	addLog(&task, "Decrypt complete")
	s.setStatus(&task, db.TaskCompleted)
	taskLog.WithFields(map[string]any{"task_id": task.ID, "path": output}).Info("task completed")
}

func (s *TaskService) setStatus(task *db.Task, status string) {
	task.Status = status
	if err := s.db.UpdateTask(task); err != nil {
		taskLog.WithFields(map[string]any{"task_id": task.ID, "error": err.Error()}).Error("failed to save task")
	}
}

func (s *TaskService) download(task *db.Task) error {
	home, err := s.accounts.HomeDir(task.AccountID)
	if err != nil {
		return err
	}
	out := filepath.Join(s.cfg.IPAsDir, task.ID+".ipa")
	_ = os.Remove(out)

	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()
	res, err := s.accounts.runner.Download(ctx, home, task.BundleID, task.AppID, out, task.ExternalVersionID, true)
	if err != nil || res.ExitCode != 0 {
		return fmt.Errorf("download: %s", firstNonEmpty(errString(err), ipatool.CombinedOutput(res)))
	}
	if !fileReady(out) {
		if out = findIPA(s.cfg.IPAsDir, task.ID); out == "" {
			return errors.New("download finished but ipa file missing")
		}
	}
	task.EncryptedPath = out
	if err := s.db.UpdateTask(task); err != nil {
		return err
	}
	taskLog.WithFields(map[string]any{"task_id": task.ID, "path": out}).Info("download succeeded")
	return nil
}

// decrypt decrypts the task's encrypted IPA with the FairPlay credential of
// the account that downloaded it, and returns the output path.
func (s *TaskService) decrypt(task *db.Task) (string, error) {
	if task.EncryptedPath == "" {
		return "", errors.New("encrypted ipa path missing")
	}
	credential, err := s.accounts.Credential(task.AccountID)
	if err != nil {
		return "", fmt.Errorf("fairplay credential unavailable: %w", err)
	}
	output := filepath.Join(s.cfg.DecryptedDir, task.ID+".ipa")
	addLog(task, "Decrypting with FairPlay credential")
	log := taskLog.WithFields(map[string]any{"task_id": task.ID, "source": task.EncryptedPath})
	log.Info("fairplay decrypt started")

	_ = os.Remove(output)
	pages, err := fairplay.DecryptIPA(task.EncryptedPath, output, credential, func(line string) {
		addLog(task, line)
	})
	if err != nil {
		log.WithField("error", err.Error()).Error("fairplay decrypt failed")
		return "", fmt.Errorf("fairplay decrypt: %w", err)
	}
	log.WithFields(map[string]any{"path": output, "pages": pages}).Info("fairplay decrypt succeeded")
	addLog(task, fmt.Sprintf("FairPlay decrypt complete (%d pages)", pages))
	return output, nil
}

func (s *TaskService) findReusableCompleted(in TaskRequestInput) (db.Task, bool) {
	tasks, err := s.db.ListCompletedTasksForVersion(in.BundleID, in.Region, in.ExternalVersionID, in.DisplayVersion)
	if err != nil {
		return db.Task{}, false
	}
	for i := range tasks {
		if fileReady(tasks[i].OutputPath) {
			return tasks[i], true
		}
	}
	return db.Task{}, false
}

// findReusableFailed finds a failed task whose encrypted IPA is still on
// disk. The IPA's SINF is bound to the account that downloaded it, so that
// account must still hold a credential.
func (s *TaskService) findReusableFailed(in TaskRequestInput) (db.Task, bool) {
	tasks, err := s.db.ListFailedTasksForVersion(in.BundleID, in.Region, in.ExternalVersionID)
	if err != nil {
		return db.Task{}, false
	}
	for i := range tasks {
		if !fileReady(tasks[i].EncryptedPath) {
			continue
		}
		if acc, err := s.accounts.Get(tasks[i].AccountID); err == nil && acc.HasCredential {
			return tasks[i], true
		}
	}
	return db.Task{}, false
}

// prepareRetry requeues a failed task. It keeps the task's account, whose
// credential matches the encrypted IPA already on disk.
func (s *TaskService) prepareRetry(t *db.Task, in TaskRequestInput) error {
	t.Status = db.TaskQueued
	t.Error = ""
	t.AppName = in.AppName
	t.DisplayVersion = in.DisplayVersion
	t.IconURL = in.IconURL
	t.AppID = in.AppID
	t.OutputPath = ""
	addLog(t, "Retry queued (encrypted IPA on disk)")
	return s.db.UpdateTask(t)
}

// fileReady reports whether path names a non-empty file.
func fileReady(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

// findIPA looks for an .ipa in dir whose name starts with taskID, for when
// ipatool wrote to a different name than requested.
func findIPA(dir, taskID string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasPrefix(name, taskID) && strings.EqualFold(filepath.Ext(name), ".ipa") {
			if path := filepath.Join(dir, name); fileReady(path) {
				return path
			}
		}
	}
	return ""
}

func addLog(task *db.Task, line string) {
	task.Logs = append(task.Logs, time.Now().UTC().Format(time.TimeOnly)+" "+line)
	if n := len(task.Logs); n > maxTaskLogs {
		task.Logs = slices.Delete(task.Logs, 0, n-maxTaskLogs)
	}
}

func (s *TaskService) fail(task *db.Task, msg string) {
	task.Error = msg
	addLog(task, msg)
	taskLog.WithFields(map[string]any{
		"task_id":   task.ID,
		"bundle_id": task.BundleID,
		"error":     msg,
	}).Error("task failed")
	s.setStatus(task, db.TaskFailed)
}
