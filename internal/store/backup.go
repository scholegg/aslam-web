package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"aslam/internal/domain"
)

// Backup grava uma cópia consistente do banco em path (VACUUM INTO): pode
// rodar com o sistema em uso, sem travar leitores.
func (s *Store) Backup(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	_ = os.Remove(path)
	_, err := s.w.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}

// BackupRotativo grava aslam-AAAAMMDD-HHMMSS.db em dir e mantém só os
// keep mais recentes.
func (s *Store) BackupRotativo(ctx context.Context, dir string, keep int) (string, error) {
	name := fmt.Sprintf("aslam-%s.db", domain.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := s.Backup(ctx, path); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return path, nil
	}
	var olds []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "aslam-") && strings.HasSuffix(e.Name(), ".db") {
			olds = append(olds, e.Name())
		}
	}
	sort.Strings(olds)
	for len(olds) > keep && keep > 0 {
		_ = os.Remove(filepath.Join(dir, olds[0]))
		olds = olds[1:]
	}
	return path, nil
}

// ScheduleBackups faz um backup por dia na hora informada (horário local).
func (s *Store) ScheduleBackups(ctx context.Context, dir string, keep, hour int, logf func(string, ...any)) {
	go func() {
		for {
			now := domain.Now()
			next := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, domain.Loc)
			if !next.After(now) {
				next = next.AddDate(0, 0, 1)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(next)):
			}
			if p, err := s.BackupRotativo(ctx, dir, keep); err != nil {
				logf("backup diário falhou: %v", err)
			} else {
				logf("backup diário gravado em %s", p)
			}
		}
	}()
}
