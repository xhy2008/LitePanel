package filemgr

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeTestZip 用普通 zip.Writer 拼一个夹具压缩包。
func makeTestZip(t *testing.T, p string, files map[string]string) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func zipEntryText(t *testing.T, archive, name string) string {
	t.Helper()
	zrc, err := openZipFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zrc.Close()
	for _, f := range zrc.File {
		n, _, ok := normalizeZipName(f.Name)
		if !ok || n != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		var b bytes.Buffer
		if _, err := b.ReadFrom(rc); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	t.Fatalf("zip 里没有 %q", name)
	return ""
}

func zipHasName(t *testing.T, archive, name string) bool {
	t.Helper()
	zrc, err := openZipFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zrc.Close()
	for _, f := range zrc.File {
		n, _, ok := normalizeZipName(f.Name)
		if ok && n == name {
			return true
		}
	}
	return false
}

func TestArchiveListStatAndFlags(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "demo.zip")
	makeTestZip(t, zp, map[string]string{
		"readme.txt":       "hello",
		"docs/guide.md":    "# guide",
		"docs/deep/a.txt":  "a",
		".hidden":          "secret",
		"docs/empty/.keep": "",
	})
	svc := NewService(Options{})
	ctx := context.Background()

	// 真实目录列表把 ZIP 标成可进入的压缩包。
	realPage, err := svc.List(ctx, dir, ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	foundZip := false
	for _, e := range realPage.Entries {
		if e.Name == "demo.zip" {
			foundZip = true
			if !e.IsArchive {
				t.Errorf("demo.zip 应标记 is_archive=true, got %+v", e)
			}
			if e.IsDir {
				t.Errorf("zip 文件本身不应该是目录")
			}
		}
	}
	if !foundZip {
		t.Fatal("目录列表里没有 demo.zip")
	}

	// 进入压缩包根目录：像目录一样列出直接子项（目录在前），过滤隐藏文件。
	page, err := svc.List(ctx, zp, ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !page.Archive {
		t.Error("压缩包列表应带 archive=true")
	}
	var names []string
	for _, e := range page.Entries {
		names = append(names, e.Name)
	}
	got := strings.Join(names, ",")
	if got != "docs,readme.txt" {
		t.Fatalf("根列表 = %q", got)
	}
	if page.Dirs != 1 || page.Files != 1 || page.Total != 2 {
		t.Errorf("计数不对: dirs=%d files=%d total=%d", page.Dirs, page.Files, page.Total)
	}
	for _, e := range page.Entries {
		if e.Name == "docs" && !e.IsDir {
			t.Error("docs 应为目录")
		}
		if e.Name == "readme.txt" {
			if e.IsDir || e.Size != 5 || !strings.HasPrefix(e.MIME, "text/plain") {
				t.Errorf("readme 条目不对: %+v", e)
			}
		}
	}

	// 显示隐藏文件能列出 .hidden。
	all, err := svc.List(ctx, zp, ListOptions{Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Entries) != 3 {
		t.Errorf("显示隐藏后应有 3 项, got %d", len(all.Entries))
	}

	// 进入包内子目录。
	sub, err := svc.List(ctx, zp+"/docs", ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sub.Path != zp+"/docs" || len(sub.Entries) != 3 {
		t.Fatalf("子目录列表不对: path=%q entries=%d", sub.Path, len(sub.Entries))
	}

	// 文件路径当目录列举 -> ErrNotDirectory。
	if _, err := svc.List(ctx, zp+"/readme.txt", ListOptions{}); !errors.Is(err, ErrNotDirectory) {
		t.Errorf("文件当目录应 ErrNotDirectory, got %v", err)
	}
	// 不存在的包内路径 -> fs.ErrNotExist。
	if _, err := svc.List(ctx, zp+"/nope", ListOptions{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("不存在应 ErrNotExist, got %v", err)
	}

	// Stat 包内文件与目录。
	e, err := svc.Stat(ctx, zp+"/readme.txt")
	if err != nil {
		t.Fatal(err)
	}
	if e.IsDir || e.Size != 5 || e.Path != zp+"/readme.txt" || !strings.HasPrefix(e.MIME, "text/plain") {
		t.Errorf("Stat 文件不对: %+v", e)
	}
	e, err = svc.Stat(ctx, zp+"/docs/deep")
	if err != nil {
		t.Fatal(err)
	}
	if !e.IsDir {
		t.Errorf("隐式目录应 is_dir=true: %+v", e)
	}
}

func TestArchiveOpenTextAndWrite(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	makeTestZip(t, zp, map[string]string{
		"note.txt": "first",
		"bin.dat":  "\x00\x01\x02",
	})
	svc := NewService(Options{})
	ctx := context.Background()

	op, err := svc.Open(ctx, zp+"/note.txt")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, op.Size)
	if _, err := op.File.Read(buf); err != nil {
		t.Fatal(err)
	}
	op.File.Close()
	if string(buf) != "first" {
		t.Errorf("Open 内容 = %q", buf)
	}

	tf, err := svc.ReadText(ctx, zp+"/note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if tf.Content != "first" || tf.Path != zp+"/note.txt" {
		t.Errorf("ReadText = %+v", tf)
	}
	if _, err := svc.ReadText(ctx, zp+"/bin.dat"); !errors.Is(err, ErrNotText) {
		t.Errorf("二进制应 ErrNotText, got %v", err)
	}
	if _, err := svc.WriteText(ctx, zp+"/note.txt", "second line"); err != nil {
		t.Fatal(err)
	}
	if got := zipEntryText(t, zp, "note.txt"); got != "second line" {
		t.Errorf("保存后内容 = %q", got)
	}
	tf, err = svc.ReadText(ctx, zp+"/note.txt")
	if err != nil || tf.Content != "second line" {
		t.Errorf("再次读取 = %+v err=%v", tf, err)
	}
}

func TestArchiveMkdirRenameDelete(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	makeTestZip(t, zp, map[string]string{
		"readme.txt":     "hello",
		"docs/guide.txt": "guide",
	})
	svc := NewService(Options{})
	ctx := context.Background()

	if err := svc.Mkdir(ctx, zp+"/newdir"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Mkdir(ctx, zp+"/newdir"); !errors.Is(err, ErrExists) {
		t.Errorf("重复新建应 ErrExists, got %v", err)
	}
	if err := svc.Rename(ctx, zp+"/readme.txt", zp+"/README.md"); err != nil {
		t.Fatal(err)
	}
	if zipHasName(t, zp, "readme.txt") || !zipHasName(t, zp, "README.md") {
		t.Error("重命名文件未生效")
	}
	if err := svc.Rename(ctx, zp+"/docs", zp+"/doc2"); err != nil {
		t.Fatal(err)
	}
	if zipHasName(t, zp, "docs/guide.txt") || zipEntryText(t, zp, "doc2/guide.txt") != "guide" {
		t.Error("重命名目录未生效")
	}
	if _, err := svc.DeleteMany(ctx, []string{zp + "/README.md"}, false); err != nil {
		t.Fatal(err)
	}
	if zipHasName(t, zp, "README.md") {
		t.Error("删除包内文件未生效")
	}
	// 删除整棵目录。
	if _, err := svc.DeleteMany(ctx, []string{zp + "/doc2"}, false); err != nil {
		t.Fatal(err)
	}
	if zipHasName(t, zp, "doc2/guide.txt") {
		t.Error("删除包内目录未生效")
	}
}

func TestArchiveCopyMoveInsideAndAcross(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	makeTestZip(t, zp, map[string]string{
		"docs/readme.txt": "hello",
		"top.txt":         "top",
	})
	svc := NewService(Options{})
	ctx := context.Background()

	// 包内复制文件到子目录。
	if err := svc.CopyInto(ctx, []string{zp + "/top.txt"}, zp+"/docs"); err != nil {
		t.Fatal(err)
	}
	if got := zipEntryText(t, zp, "docs/top.txt"); got != "top" {
		t.Errorf("包内复制内容 = %q", got)
	}
	if !zipHasName(t, zp, "top.txt") {
		t.Error("复制不应删除源")
	}

	// 包内移动（剪切+粘贴）文件到新建目录。
	if err := svc.Mkdir(ctx, zp+"/other"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MoveMany(ctx, []string{zp + "/top.txt"}, zp+"/other", nopProgress); err != nil {
		t.Fatal(err)
	}
	if zipHasName(t, zp, "top.txt") || !zipHasName(t, zp, "other/top.txt") {
		t.Error("移动包内条目未生效")
	}

	// 包内导出到真实目录。
	realDst := filepath.Join(dir, "out")
	if err := os.Mkdir(realDst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := svc.CopyInto(ctx, []string{zp + "/docs"}, realDst); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(realDst, "docs", "readme.txt")); err != nil || string(b) != "hello" {
		t.Errorf("导出到真实目录失败: %q err=%v", b, err)
	}
	// 包内文件移动到真实目录。
	realDst2 := filepath.Join(dir, "out2")
	if err := os.Mkdir(realDst2, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MoveMany(ctx, []string{zp + "/other/top.txt"}, realDst2, nopProgress); err != nil {
		t.Fatal(err)
	}
	if zipHasName(t, zp, "other/top.txt") {
		t.Error("移动到真实目录后包内应删源")
	}
	if b, err := os.ReadFile(filepath.Join(realDst2, "top.txt")); err != nil || string(b) != "top" {
		t.Errorf("移动到真实目录失败: %q err=%v", b, err)
	}

	// 真实文件复制到压缩包内。
	srcFile := filepath.Join(dir, "local.txt")
	if err := os.WriteFile(srcFile, []byte("local"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.CopyInto(ctx, []string{srcFile}, zp+"/docs"); err != nil {
		t.Fatal(err)
	}
	if got := zipEntryText(t, zp, "docs/local.txt"); got != "local" {
		t.Errorf("真实文件复制进压缩包内容 = %q", got)
	}
	// 真实文件移动进压缩包（删除真实源）。
	if _, err := svc.MoveMany(ctx, []string{srcFile}, zp, nopProgress); err != nil {
		t.Fatal(err)
	}
	if got := zipEntryText(t, zp, "local.txt"); got != "local" {
		t.Errorf("真实文件移动进压缩包 = %q", got)
	}
	if _, err := os.Stat(srcFile); !errors.Is(err, fs.ErrNotExist) {
		t.Error("移动后真实源应已删除")
	}
}

func TestArchiveExtract(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	makeTestZip(t, zp, map[string]string{
		"docs/guide.txt": "guide",
		"top.txt":        "hello",
		"empty/":         "",
	})
	svc := NewService(Options{})
	ctx := context.Background()
	out := filepath.Join(dir, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Extract(ctx, zp, out)
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 2 || res.Bytes != int64(len("guide")+len("hello")) {
		t.Errorf("Extract = %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(out, "docs", "guide.txt")); err != nil || string(b) != "guide" {
		t.Errorf("解压内容不对: %q err=%v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(out, "empty")); err != nil || !fi.IsDir() {
		t.Errorf("空目录未解出: %v", err)
	}
	// 再次解压撞同名文件应拒绝，且不覆盖原内容。
	if _, err := svc.Extract(ctx, zp, out); !errors.Is(err, ErrExists) {
		t.Errorf("重复解压应 ErrExists, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "top.txt")); string(b) != "hello" {
		t.Error("失败的重复解压不应覆盖已有文件")
	}
	// 不存在的目标目录。
	if _, err := svc.Extract(ctx, zp, filepath.Join(dir, "missing")); !errors.Is(err, ErrNotDirectory) {
		t.Errorf("目标不存在应 ErrNotDirectory, got %v", err)
	}
	// zip-slip 条目必须拒绝且不在目标外写文件。
	bad := filepath.Join(dir, "evil.zip")
	makeTestZip(t, bad, map[string]string{"../evil.txt": "bad", "ok.txt": "ok"})
	out2 := filepath.Join(dir, "out2")
	if err := os.Mkdir(out2, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Extract(ctx, bad, out2); !errors.Is(err, ErrBadPath) {
		t.Errorf("zip slip 应 ErrBadPath, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("zip slip 不应写到目标目录之外")
	}
	if _, err := os.Stat(filepath.Join(out2, "ok.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("校验失败前不应先写任何文件")
	}
}

func TestArchiveZipDownloadEntries(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	makeTestZip(t, zp, map[string]string{"docs/a.txt": "a", "b.txt": "b"})
	svc := NewService(Options{})
	ctx := context.Background()
	var buf bytes.Buffer
	if err := svc.Zip(ctx, []string{zp + "/b.txt", zp + "/docs"}, &buf); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "b.txt") || !strings.Contains(joined, "docs/a.txt") {
		t.Errorf("打包条目 = %s", joined)
	}
}
