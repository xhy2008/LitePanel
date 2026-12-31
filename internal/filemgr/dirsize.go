package filemgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// dirSizeTimeout 限制单次目录大小统计，避免一个几十万文件的目录把请求
// 挂到浏览器超时；超时后前端会显示失败原因，列表其余功能不受影响。
const dirSizeTimeout = 30 * time.Second

// DirSize 用 du 统计目录总大小（字节）。只接受目录：属性对话框对普通
// 文件直接显示列表里的大小，不需要递归。
//
// 用 du 而不是自己 filepath.WalkDir：du 是系统自带、经过充分验证的实现，
// 对大目录的遍历/硬链接去重/权限细节都不需要我们重新造一遍。输出第一列
// 是字节数（-b 为 apparent size，与列表里的文件大小同一口径），路径可能
// 含空格，所以只取第一列。
func (s *Service) DirSize(ctx context.Context, p string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if vp, ok, aerr := s.archivePathOf(p); aerr != nil {
		return 0, aerr
	} else if ok && vp.inner != "" {
		return s.dirSizeArchive(ctx, vp)
	}
	full, err := AbsClean(p)
	if err != nil {
		return 0, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return 0, err // fs.ErrNotExist → 404；fs.ErrPermission → 403
	}
	if !fi.IsDir() {
		return 0, fmt.Errorf("%w: %s", ErrNotDirectory, full)
	}
	runCtx, cancel := context.WithTimeout(ctx, dirSizeTimeout)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "du", "-sb", "--", full).Output()
	if err != nil {
		if runCtx.Err() != nil {
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				return 0, fmt.Errorf("统计目录大小超时（超过 %s）", dirSizeTimeout)
			}
			return 0, runCtx.Err()
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			msg := strings.TrimSpace(string(ee.Stderr))
			if msg == "" {
				msg = ee.Error()
			}
			// du 因权限/IO 错误退出：错误里带上路径与原始原因，属性框
			// 直接把后端文本显示出来，用户知道是哪个目录出了问题。
			return 0, fmt.Errorf("统计目录大小失败 (%s): %s", full, msg)
		}
		return 0, fmt.Errorf("统计目录大小失败 (%s): %w", full, err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return 0, fmt.Errorf("统计目录大小失败 (%s): du 输出为空", full)
	}
	n, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("统计目录大小失败 (%s): 无法解析 du 输出 %q", full, fields[0])
	}
	return n, nil
}
