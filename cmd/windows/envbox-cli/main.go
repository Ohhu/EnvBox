//go:build windows

// Command envbox-cli is the EnvBox command line companion.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"

	"github.com/Ohhu/EnvBox/internal/core/apperr"
	"github.com/Ohhu/EnvBox/internal/core/buildinfo"
	"github.com/Ohhu/EnvBox/internal/windows/appenv"
	"github.com/Ohhu/EnvBox/internal/windows/apply"
	"github.com/Ohhu/EnvBox/internal/windows/shell"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

func main() {
	c := console{os.Stdin, os.Stdout, os.Stderr}
	os.Exit(runCLI(os.Args[1:], c.out, c.errOut, c.execute))
}

type console struct{ in, out, errOut *os.File }

func runCLI(args []string, out, errOut io.Writer, execute func(command) (int, error)) int {
	cmd, err := parseCommand(args)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	var code int
	if cmd.help {
		_, err = io.WriteString(out, helpText(cmd.name))
	} else {
		code, err = execute(cmd)
	}
	if err != nil {
		fmt.Fprintln(errOut, apperr.User(err))
		return 1
	}
	return code
}

func (c console) execute(cmd command) (int, error) {
	switch cmd.name {
	case "version":
		return 0, cmdVersion(c.out)
	case "profiles":
		return 0, cmdProfiles(c.out)
	case "describe", "exec":
		provider, err := appenv.NewProvider()
		if err != nil {
			return 1, fmt.Errorf("初始化配置库失败：%w", err)
		}
		if cmd.name == "exec" {
			return provider.Run(cmd.args, cmd.exec, c.in, c.out, c.errOut)
		}
		description, err := provider.Describe(cmd.args)
		if err != nil {
			return 1, fmt.Errorf("读取配置库失败：%w", err)
		}
		return 0, encode(c.out, description)
	case "apply", "deactivate":
		return 0, c.changeActivation(cmd)
	case "shell status", "shell install", "shell uninstall":
		return 0, cmdShell(c.out, cmd.name)
	case "update check", "update download", "update install", "update pending", "update settings":
		return 0, cmdUpdate(c.out, cmd)
	case "import":
		return 0, cmdImport(cmd.archive, c.in, c.out, appendToVault)
	case "uninstall-cleanup":
		return 0, cmdUninstallCleanup(c.out)
	default:
		return 1, errors.New("未实现的命令")
	}
}

func cmdVersion(out io.Writer) error {
	signer := buildinfo.SignerThumbprint
	if !buildinfo.SigningConfigured() {
		signer = "(未签名构建)"
	}
	_, err := fmt.Fprintf(out, "EnvBox %s\n  build     %s\n  commit    %s\n  built     %s\n  channel   %s\n  windows   %s\n  update    %s\n  signer    %s\n", buildinfo.Version, buildinfo.BuildNumber, buildinfo.Commit, buildinfo.BuildDate, buildinfo.Channel, runtime.GOARCH, buildinfo.UpdateRepo, signer)
	return err
}

func cmdProfiles(out io.Writer) error {
	store, err := vault.NewStore()
	if err != nil {
		return fmt.Errorf("初始化配置库失败：%w", err)
	}
	payload, err := store.Load()
	if err != nil {
		return fmt.Errorf("读取配置库失败：%w", err)
	}
	type row struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Variables int    `json:"variables"`
		Secrets   int    `json:"secrets"`
		Active    bool   `json:"active"`
	}
	rows := make([]row, 0, len(payload.Profiles))
	for _, p := range payload.Profiles {
		active := payload.ActiveProfileID != nil && p.ID == *payload.ActiveProfileID
		rows = append(rows, row{ID: p.ID, Name: p.Name, Variables: len(p.Variables), Secrets: p.SecretCount(), Active: active})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return encode(out, rows)
}

func (c console) changeActivation(cmd command) error {
	integration, err := shell.New()
	if err != nil {
		return fmt.Errorf("初始化 Shell 集成失败：%w", err)
	}
	store, err := vault.NewStore()
	if err != nil {
		return fmt.Errorf("初始化配置库失败：%w", err)
	}
	svc := apply.Service{Store: store, Env: winsys.NewConfigurableEnvStore(), Broadcast: winsys.Broadcaster(), Shell: integration}
	var report *apply.Report
	var action string
	if cmd.name == "deactivate" {
		action = "停用"
		report, err = svc.Deactivate()
	} else {
		action = "应用"
		ref := ""
		if len(cmd.args) == 1 {
			ref = cmd.args[0]
		}
		report, err = svc.Activate(ref)
	}
	if err != nil {
		// Partial writes are diagnostics, not a successful result.
		if report != nil {
			_ = encode(c.errOut, report)
		}
		return fmt.Errorf("%s失败：%w", action, err)
	}
	return encode(c.out, report)
}

func cmdShell(out io.Writer, action string) error {
	integration, err := shell.New()
	if err != nil {
		return fmt.Errorf("初始化 Shell 集成失败：%w", err)
	}
	switch action {
	case "shell status":
	case "shell install", "shell uninstall":
		if err := setShellIntegration(integration, action == "shell install"); err != nil {
			return err
		}
	default:
		return errors.New("未知的 Shell 操作")
	}
	return encode(out, integration.Status())
}

func setShellIntegration(integration *shell.Integration, install bool) error {
	store, err := vault.NewStore()
	if err != nil {
		return fmt.Errorf("初始化配置库失败：%w", err)
	}
	// apply and deactivate also change the snapshot; never install a hook for a stale profile.
	return store.WithWriteLock(func(locked *vault.Store) error {
		if !install {
			if err := errors.Join(integration.Uninstall(), integration.RemoveActivation()); err != nil {
				return fmt.Errorf("移除 Shell 集成失败：%w", err)
			}
			return nil
		}
		payload, err := locked.Load()
		if err != nil {
			return fmt.Errorf("读取配置库失败：%w", err)
		}
		if err = integration.SyncActivation(payload.ActiveProfile()); err != nil {
			return fmt.Errorf("更新激活快照失败：%w", err)
		}
		if err = integration.Install(); err != nil {
			return fmt.Errorf("安装 Shell 集成失败：%w", err)
		}
		return nil
	})
}

func cmdUninstallCleanup(out io.Writer) error {
	var failures []error
	if err := winsys.NewUserAutostart().Disable(); err != nil {
		failures = append(failures, fmt.Errorf("清除自启动项失败：%w", err))
	}
	integration, err := shell.New()
	if err != nil {
		failures = append(failures, fmt.Errorf("定位 Shell 集成失败：%w", err))
	} else if err := setShellIntegration(integration, false); err != nil {
		failures = append(failures, err)
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "已清除 EnvBox 注册的启动项与 Shell 集成")
	return err
}

func encode(out io.Writer, v any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(v)
}
