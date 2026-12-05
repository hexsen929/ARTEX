// Package tools 管理外部工具二进制的钉版清单与完整性自检（期 6 部署链加固）。
//
// 平台依赖一批外部工具：隧道工具（suo5/chisel，见 tunnel/）与军火库常用工具
// （gogo/naabu/httpx/katana/fscan/impacket/…，通常放 data/tools/ 下，经 tools 表
// shell 行告知模型可在 Bash 中直接调用）。清单（packaging/tools-manifest.json)
// 记录每个工具的名称/用途/版本/平台/sha256/相对路径；sha256 为空串表示「未钉」
// （尚不知道正确哈希，宁可留空也不编造）。启动与 `openai doctor` 共用这里的
// Load/Check：存在的二进制且清单里钉了哈希的才校验，不匹配只警告不阻断（用户
// 可能自编译）；清单文件本身缺失（开发态）由调用方静默跳过。
package tools

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hexsen929/openai/config"
)

// Entry 是清单里一个外部工具的记录。
type Entry struct {
	Name               string    `json:"name"`                          // 工具名（唯一）
	Purpose            string    `json:"purpose"`                       // 用途（一行话）
	Version            string    `json:"version"`                       // 钉的版本；空 = 未钉
	Platform           string    `json:"platform"`                      // 适用平台（如 linux/amd64;any = 不限）
	SHA256             string    `json:"sha256"`                        // 钉的 sha256；空串 = 未钉（不校验）
	Path               string    `json:"path"`                          // 相对 data 目录的路径（文件或目录）
	Env                string    `json:"env"`                           // 可选：覆盖路径的环境变量（如 OPENAI_SUO5_PATH)
	Category           string    `json:"category"`                      // tunnel（隧道） | arsenal（军火库）
	Execution          string    `json:"execution,omitempty"`           // host | target | resource; empty preserves legacy target-payload inference
	Variants           []Variant `json:"variants,omitempty"`            // platform-specific paths and hashes; never inherit another platform hash
	ResolvedExecutable string    `json:"resolved_executable,omitempty"` // optional real command behind a pinned shim
	ResolvedSHA256     string    `json:"resolved_sha256,omitempty"`
}

// Variant pins one host or target platform independently of the legacy entry.
// A blank hash intentionally means unpinned, even when Entry.SHA256 is set.
type Variant struct {
	Platform           string `json:"platform"`
	Path               string `json:"path,omitempty"`
	Version            string `json:"version,omitempty"`
	SHA256             string `json:"sha256,omitempty"`
	ResolvedExecutable string `json:"resolved_executable,omitempty"`
	ResolvedSHA256     string `json:"resolved_sha256,omitempty"`
}

// Manifest 是 tools-manifest.json 的整体结构。
type Manifest struct {
	Tools []Entry `json:"tools"`
}

// ManifestPath 解析清单文件路径：
//
//	env OPENAI_TOOLS_MANIFEST  >  BaseDir()/packaging/tools-manifest.json
//
// 返回的路径可能不存在（开发态/裁剪部署）——调用方用 os.IsNotExist 判断后静默跳过。
func ManifestPath() string {
	if v := strings.TrimSpace(os.Getenv("OPENAI_TOOLS_MANIFEST")); v != "" {
		return v
	}
	return filepath.Join(config.BaseDir(), "packaging", "tools-manifest.json")
}

// ManifestPathForData prefers a verified deployment-local manifest while keeping
// an explicit OPENAI_TOOLS_MANIFEST override and the source catalog fallback.
// It only checks file metadata; it never generates or rewrites a manifest.
func ManifestPathForData(dataDir string) string {
	if v := strings.TrimSpace(os.Getenv("OPENAI_TOOLS_MANIFEST")); v != "" {
		return v
	}
	local := filepath.Join(dataDir, "tools", "tools-manifest.local.json")
	if st, err := os.Stat(local); err == nil && st.Mode().IsRegular() {
		return local
	}
	return ManifestPath()
}

// Load 读取并解析清单文件。文件缺失时返回的 error 满足 os.IsNotExist。
func Load(path string) (*Manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 2<<20 {
		return nil, fmt.Errorf("tool manifest exceeds 2 MiB")
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Status 是单个工具的自检结论。
type Status int

const (
	StatusOK       Status = iota // 存在；若钉了哈希则一致
	StatusUnpinned               // 存在，但清单未钉哈希（只报存在，不校验）
	StatusMissing                // 缺失（精简环境常态，不视为故障）
	StatusMismatch               // 存在但哈希与清单不符（只警告，可能自编译）
)

// CheckResult 是单个工具的自检结果。
type CheckResult struct {
	Entry            Entry
	Status           Status
	Path             string // 实际解析出的绝对/相对路径（env 覆盖优先）
	Actual           string // 实际 sha256（算了才有）
	ActualPlatform   string // executable header platform, if recognizable
	PlatformWarning  string // a different-platform checksum is not a corruption finding
	HostIncompatible bool   // known host-side executable cannot run on this host
	ResolvedPath     string // real command behind a pinned shim, when declared
	ResolvedActual   string // independently calculated hash of that command
	ResolvedWarning  string // missing, changed or incompatible underlying command
}

// Check 对清单里每个工具做存在性 + （钉了哈希的）sha256 校验。dataDir 是 data
// 目录；条目带 env 且环境变量已设置时优先用环境变量指定的路径（与 tunnel 子系统
// 的解析顺序一致）。目录条目只做存在性检查（无法对目录算单哈希）。
func Check(m *Manifest, dataDir string) []CheckResult {
	return CheckContext(context.Background(), m, dataDir)
}

// CheckContext bounds inventory hashing without executing any listed command.
func CheckContext(ctx context.Context, m *Manifest, dataDir string) []CheckResult {
	if m == nil {
		return nil
	}
	out := make([]CheckResult, 0, len(m.Tools))
	for _, e := range m.Tools {
		if ctx.Err() != nil {
			break
		}
		// Target resources belong to the target platform, not the machine running
		// OpenAI. Check all declared variants without selecting by host OS.
		if IsTargetArtifact(e) && len(e.Variants) > 0 {
			for _, v := range e.Variants {
				out = append(out, CheckEntryContext(ctx, applyVariant(e, v), dataDir))
			}
			continue
		}
		out = append(out, CheckEntryContext(ctx, e, dataDir))
	}
	return out
}

// CheckEntry 校验单个清单条目（见 Check)。
func CheckEntry(e Entry, dataDir string) CheckResult {
	return CheckEntryContext(context.Background(), e, dataDir)
}

func CheckEntryContext(ctx context.Context, e Entry, dataDir string) (r CheckResult) {
	host := runtime.GOOS + "/" + runtime.GOARCH
	selectionWarning := ""
	if len(e.Variants) > 0 {
		platform := host
		if IsTargetArtifact(e) {
			platform = e.Platform
		}
		selected, ok := selectVariant(e, platform)
		if ok {
			e = selected
		} else {
			// An explicit environment override may still point at a valid native
			// tool. Inspect it, but never apply a checksum from another platform.
			e.SHA256, e.Version, e.Platform, e.Variants = "", "", "", nil
			e.ResolvedExecutable, e.ResolvedSHA256 = "", ""
			selectionWarning = "清单未提供 " + platform + " 的唯一平台版本；请补充匹配平台的工具清单"
		}
	}
	r = CheckResult{Entry: e, Status: StatusMissing, PlatformWarning: selectionWarning}
	defer func() { checkResolvedEntry(ctx, &r, dataDir, host) }()
	p := ""
	if e.Env != "" {
		p = strings.TrimSpace(os.Getenv(e.Env))
	}
	if p == "" {
		if strings.TrimSpace(e.Path) == "" {
			r.PlatformWarning = "工具清单未设置文件或目录路径"
			return r
		}
		p = filepath.Join(dataDir, filepath.FromSlash(e.Path))
	}
	r.Path = p
	st, err := os.Stat(p)
	if err != nil {
		return r
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		r.PlatformWarning = "工具路径不是普通文件或目录"
		return r
	}
	want := strings.ToLower(strings.TrimSpace(e.SHA256))
	if st.IsDir() || want == "" {
		r.Status = StatusUnpinned
	} else {
		r.Status = StatusOK
	}
	if !st.IsDir() {
		r.ActualPlatform = InspectExecutablePlatform(p)
	}
	target := IsTargetArtifact(e)
	hostExecution := !target && e.Execution != "resource"
	if hostExecution && r.ActualPlatform != "" && !PlatformMatches(r.ActualPlatform, host) {
		r.HostIncompatible = true
		r.PlatformWarning = "本机工具架构为 " + r.ActualPlatform + "，当前主机为 " + host
		r.Status = StatusUnpinned
		return r
	}
	if hostExecution && e.Platform != "" && e.Platform != "any" && !PlatformMatches(e.Platform, host) {
		r.PlatformWarning = "清单校验值适用于 " + e.Platform + "，当前主机为 " + host + "；请提供本机版本并单独钉版"
		r.Status = StatusUnpinned
		return r
	}
	if target && r.ActualPlatform != "" && e.Platform != "" && e.Platform != "any" && !PlatformMatches(e.Platform, r.ActualPlatform) {
		r.PlatformWarning = "目标侧资源架构为 " + r.ActualPlatform + "，清单声明为 " + e.Platform
	}
	if hostExecution && r.ActualPlatform != "" && runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
		r.HostIncompatible = true
		r.PlatformWarning = "本机工具缺少执行权限"
		r.Status = StatusUnpinned
		return r
	}
	if st.IsDir() || want == "" {
		return r
	}
	sum, err := fileSHA256Context(ctx, p)
	if err != nil {
		r.Status = StatusMissing
		return r // 存在但不可读按缺失算，运行时会有更明确的报错
	}
	r.Actual = sum
	if sum == want {
		r.Status = StatusOK
	} else {
		r.Status = StatusMismatch
	}
	return r
}

// checkResolvedEntry pins a real command independently of its launcher shim.
// Python commands may be plain source files, while native commands also have
// their headers checked. No supplied command is executed by this check.
func checkResolvedEntry(ctx context.Context, r *CheckResult, dataDir, host string) {
	e := r.Entry
	if e.ResolvedExecutable == "" && e.ResolvedSHA256 == "" {
		return // legacy entries do not claim an underlying-command pin
	}
	fail := func(status Status, message string) {
		r.ResolvedWarning = message
		if r.Status != StatusMissing && (r.Status != StatusMismatch || status == StatusMissing) {
			r.Status = status
		}
	}
	if strings.TrimSpace(e.ResolvedExecutable) == "" {
		fail(StatusMissing, "底层入口路径缺失")
		return
	}
	p := filepath.FromSlash(e.ResolvedExecutable)
	if !filepath.IsAbs(p) {
		p = filepath.Join(dataDir, p)
	}
	r.ResolvedPath = p
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		fail(StatusMissing, "底层入口缺失或不是普通文件："+p)
		return
	}
	actualPlatform := InspectExecutablePlatform(p)
	target := IsTargetArtifact(e)
	if !target && e.Execution != "resource" && actualPlatform != "" && !PlatformMatches(actualPlatform, host) {
		r.HostIncompatible = true
		fail(StatusUnpinned, "底层入口架构为 "+actualPlatform+"，当前主机为 "+host+"："+p)
		return
	}
	if target && actualPlatform != "" && e.Platform != "" && e.Platform != "any" && !PlatformMatches(actualPlatform, e.Platform) {
		fail(StatusUnpinned, "底层目标入口架构为 "+actualPlatform+"，清单声明为 "+e.Platform+"："+p)
		return
	}
	if !target && e.Execution != "resource" && actualPlatform != "" && runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
		r.HostIncompatible = true
		fail(StatusUnpinned, "底层入口缺少执行权限："+p)
		return
	}
	want := strings.ToLower(strings.TrimSpace(e.ResolvedSHA256))
	if want == "" {
		fail(StatusUnpinned, "底层入口未钉 sha256："+p)
		return
	}
	sum, err := fileSHA256Context(ctx, p)
	if err != nil {
		fail(StatusMissing, "底层入口不可读取："+p)
		return
	}
	r.ResolvedActual = sum
	if sum != want {
		fail(StatusMismatch, "底层入口 sha256 不匹配（期望 "+want+"，实际 "+sum+"）："+p)
	}
}

// IsTargetArtifact reports whether a resource is intended for a remote target.
// Legacy names retain their existing role when execution is omitted.
func IsTargetArtifact(e Entry) bool {
	if e.Execution != "" {
		return e.Execution == "target"
	}
	switch strings.ToLower(e.Name) {
	case "mimikatz", "lazagne", "ligolo-agent", "peass", "suo5-payloads":
		return true
	}
	return false
}

// PlatformMatches compares comma-separated platform sets (including fat Mach-O
// headers). A match requires a platform in common; "any" matches either side.
func PlatformMatches(list, want string) bool {
	for _, p := range strings.Split(list, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		for _, q := range strings.Split(want, ",") {
			q = strings.TrimSpace(q)
			if q != "" && (p == q || p == "any" || q == "any") {
				return true
			}
		}
	}
	return false
}

func applyVariant(e Entry, v Variant) Entry {
	e.Platform = strings.TrimSpace(v.Platform)
	if v.Path != "" {
		e.Path = v.Path
	}
	e.Version, e.SHA256, e.Variants = v.Version, v.SHA256, nil
	e.ResolvedExecutable, e.ResolvedSHA256 = v.ResolvedExecutable, v.ResolvedSHA256
	return e
}

func selectVariant(e Entry, platform string) (Entry, bool) {
	var exact, fallback *Variant
	for i := range e.Variants {
		v := &e.Variants[i]
		if strings.TrimSpace(v.Platform) == "any" {
			if fallback != nil {
				return e, false
			}
			fallback = v
		} else if PlatformMatches(v.Platform, platform) {
			if exact != nil {
				return e, false
			}
			exact = v
		}
	}
	if exact != nil {
		return applyVariant(e, *exact), true
	}
	if fallback != nil {
		return applyVariant(e, *fallback), true
	}
	return e, false
}

// InspectExecutablePlatform only reads ELF, PE and Mach-O headers; it never
// runs the supplied tool. Unknown or malformed executable formats return "".
func InspectExecutablePlatform(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var magic [4]byte
	if _, err = f.ReadAt(magic[:], 0); err != nil {
		return ""
	}
	if string(magic[:]) == "\x7fELF" {
		image, err := elf.NewFile(f)
		if err != nil {
			return ""
		}
		arch := ""
		switch image.Machine {
		case elf.EM_X86_64:
			arch = "amd64"
		case elf.EM_AARCH64:
			arch = "arm64"
		case elf.EM_386:
			arch = "386"
		case elf.EM_ARM:
			arch = "arm"
		}
		if arch != "" {
			return "linux/" + arch
		}
		return ""
	}
	if magic[0] == 'M' && magic[1] == 'Z' {
		image, err := pe.NewFile(f)
		if err != nil {
			return ""
		}
		switch image.Machine {
		case pe.IMAGE_FILE_MACHINE_AMD64:
			return "windows/amd64"
		case pe.IMAGE_FILE_MACHINE_ARM64:
			return "windows/arm64"
		case pe.IMAGE_FILE_MACHINE_I386:
			return "windows/386"
		}
		return ""
	}
	arch := func(cpu macho.Cpu) string {
		switch cpu {
		case macho.CpuAmd64:
			return "darwin/amd64"
		case macho.CpuArm64:
			return "darwin/arm64"
		case macho.Cpu386:
			return "darwin/386"
		case macho.CpuArm:
			return "darwin/arm"
		}
		return ""
	}
	v := binary.BigEndian.Uint32(magic[:])
	if v == macho.MagicFat {
		image, err := macho.NewFatFile(f)
		if err != nil {
			return ""
		}
		var platforms []string
		for _, a := range image.Arches {
			if p := arch(a.Cpu); p != "" {
				platforms = append(platforms, p)
			}
		}
		return strings.Join(platforms, ",")
	}
	if image, err := macho.NewFile(f); err == nil {
		return arch(image.Cpu)
	}
	return ""
}

// fileSHA256 算文件的 sha256（与 tunnel/deploy.go 里的供应链自检同一口径）。
func fileSHA256(path string) (string, error) {
	return fileSHA256Context(context.Background(), path)
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func fileSHA256Context(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, contextReader{ctx: ctx, r: f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
