package componentupdate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	active      = StateDir + "/active.json"
	draft       = StateDir + "/draft"
	transaction = StateDir + "/transaction"
)

var ErrRecovery = errors.New("组件更新事务需要恢复")

type change struct {
	ID      string
	Existed bool
}

type journal struct {
	Envelope []byte
	Changes  []change
}

func entryPath(dir, prefix string, i int) string {
	return filepath.Join(dir, fmt.Sprintf("%s-%d", prefix, i))
}

func readState(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("更新状态文件过大")
	}
	return b, err
}

func writeState(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func validatePaths(root *os.Root, name string) error {
	for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("组件路径包含非普通目录：%s", dir)
		}
	}
	return nil
}

func backup(root *os.Root, source, dest string) error {
	if err := root.Link(source, dest); err == nil {
		return nil
	}
	in, err := root.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dest + ".tmp"
	out, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, dest)
}

func recoverTransaction(root *os.Root, options Options) error {
	info, err := root.Lstat(transaction)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("组件事务目录无效")
	}
	raw, err := readState(root, transaction+"/journal.json", 2*MaxManifest)
	if err != nil {
		return err
	}
	var tx journal
	if err := json.Unmarshal(raw, &tx); err != nil {
		return err
	}
	m, err := verify(tx.Envelope, options.Key, options.Assembly, options.Targets)
	if err != nil {
		return err
	}
	current, err := readState(root, active, MaxManifest)
	if err != nil {
		return err
	}
	if options.BeforeInstall != nil {
		if err := options.BeforeInstall(); err != nil {
			return err
		}
	}
	pending, err := readState(root, transaction+"/release.json", MaxManifest)
	if err != nil {
		return err
	}
	if pending == nil && !bytes.Equal(current, tx.Envelope) {
		return errors.New("组件事务缺少提交标记")
	}
	if pending != nil {
		ids := make(map[string]bool, len(m.Components))
		for _, c := range m.Components {
			ids[c.ID] = true
		}
		for _, c := range tx.Changes {
			if !ids[c.ID] {
				return errors.New("组件恢复记录无效")
			}
			delete(ids, c.ID)
		}
		for i := len(tx.Changes) - 1; i >= 0; i-- {
			change := tx.Changes[i]
			dest := options.Targets[change.ID]
			if err := validatePaths(root, dest); err != nil {
				return err
			}
			if change.Existed {
				saved := entryPath(transaction, "old", i)
				info, err := root.Lstat(saved)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return errors.New("组件备份不是普通文件")
				}
				if err := root.Rename(saved, dest); err != nil {
					return err
				}
			} else if err := root.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return finishTransaction(root)
}

// Remove the transaction name atomically before deleting stale backups.
func finishTransaction(root *os.Root) error {
	old := StateDir + "/finished"
	if err := root.RemoveAll(old); err != nil {
		return err
	}
	if err := root.Rename(transaction, old); err != nil {
		return err
	}
	_ = root.RemoveAll(old)
	return nil
}

func commit(root *os.Root, options Options, tx journal) error {
	data, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	if err := writeState(root, draft+"/journal.json", data); err != nil {
		return err
	}
	if err := writeState(root, draft+"/release.json", tx.Envelope); err != nil {
		return err
	}
	if err := root.Rename(draft, transaction); err != nil {
		return err
	}
	if err := replace(root, options.Targets, tx); err != nil {
		if recovery := recoverTransaction(root, options); recovery != nil {
			return errors.Join(ErrRecovery, err, recovery)
		}
		return err
	}
	// The new manifest is the commit marker. Cleanup can also run next launch.
	_ = finishTransaction(root)
	return nil
}

func replace(root *os.Root, targets map[string]string, tx journal) error {
	for i, change := range tx.Changes {
		dest := targets[change.ID]
		if err := validatePaths(root, dest); err != nil {
			return err
		}
		if change.Existed {
			if err := backup(root, dest, entryPath(transaction, "old", i)); err != nil {
				return err
			}
		}
		if err := root.Rename(entryPath(transaction, "new", i), dest); err != nil {
			return err
		}
	}
	return root.Rename(transaction+"/release.json", active)
}
