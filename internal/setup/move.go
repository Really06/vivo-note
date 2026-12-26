package setup

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

var (
	errConflict = errors.New("所选文件夹里已有另一份笔记数据，请换一个文件夹")
	errForeign  = errors.New("所选文件夹里已有其他程序的 data 文件夹，请换一个文件夹")
	errInside   = errors.New("所选文件夹是现有数据所在的位置，请换一个文件夹")
	errBusy     = errors.New("笔记数据正被占用，请关闭相关程序后重试")
)

// prepareData 让 to 成为数据目录：把现有数据搬过去并登记。出错时现有数据留在原处，仍可使用。
func prepareData(to string) error {
	from := registered()
	if from == "" || !hasNotes(from) {
		from = legacyDir()
	}
	if !hasNotes(from) || strings.EqualFold(from, to) {
		from = ""
	}
	if err := checkTarget(to, from); err != nil {
		return err
	}
	if from != "" {
		if err := moveDir(from, to); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return fmt.Errorf("无法在所选文件夹中写入，请换一个文件夹：%w", err)
	}
	_ = restrict(to) // FAT 等文件系统不支持权限，不影响使用
	return register(to)
}

func checkTarget(to, from string) error {
	if from != "" && within(to, from) {
		return errInside
	}
	if hasNotes(to) {
		if from != "" {
			return errConflict
		}
		return nil
	}
	if left, err := os.ReadDir(to); err == nil && len(left) > 0 && !strings.EqualFold(registered(), to) {
		return errForeign
	}
	return nil
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(strings.ToLower(dir), strings.ToLower(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, `..\`)
}

var moveWait = 10 * time.Second // WebView2 的进程会晚几秒退出

// moveDir 搬移目录。同一磁盘直接改名；跨磁盘先复制并逐个核对，再删除原目录。
func moveDir(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return fmt.Errorf("无法在所选文件夹中写入，请换一个文件夹：%w", err)
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, os.ErrNotExist) { // 只会删除空目录
		return errForeign
	}
	for end := time.Now().Add(moveWait); ; time.Sleep(250 * time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil {
			return nil
		}
		if errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) {
			return copyThenRemove(from, to)
		}
		if time.Now().After(end) {
			return fmt.Errorf("%w（%v）", errBusy, err)
		}
	}
}

func copyThenRemove(from, to string) error {
	// 先在原磁盘上改名再改回，确认没有程序正在使用
	probe := from + ".moving"
	for end := time.Now().Add(moveWait); ; time.Sleep(250 * time.Millisecond) {
		err := os.Rename(from, probe)
		if err == nil {
			err = os.Rename(probe, from)
			if err != nil {
				return fmt.Errorf("数据目录暂时改名为 %s，未能改回：%w", probe, err)
			}
			break
		}
		if time.Now().After(end) {
			return fmt.Errorf("%w（%v）", errBusy, err)
		}
	}
	tmp := to + ".moving"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := copyDir(from, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("复制笔记数据失败，原数据没有改动：%w", err)
	}
	if err := os.Rename(tmp, to); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	_ = os.RemoveAll(from) // 新位置已核对无误；删不净只会留下多余文件
	return nil
}

func copyDir(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("不支持的文件 %s", rel)
		}
		return copyFile(p, dst)
	})
}

// copyFile 复制后重新读取核对，并保留修改时间（凭证的登录时间可能由它推算）。
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	want, got := sha256.New(), sha256.New()
	if _, err := io.Copy(out, io.TeeReader(in, want)); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(got, out); err != nil {
		return err
	}
	if string(want.Sum(nil)) != string(got.Sum(nil)) {
		return fmt.Errorf("%s 核对不一致", filepath.Base(from))
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, fi.ModTime(), fi.ModTime())
}

// restrict 只允许当前用户、系统和管理员访问。安装到用户目录以外时，默认权限会让本机其他账户读到笔记。
func restrict(dir string) error {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + u.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
