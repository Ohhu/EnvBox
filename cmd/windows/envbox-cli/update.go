//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Ohhu/EnvBox/internal/core/apperr"
	"github.com/Ohhu/EnvBox/internal/windows/settings"
	"github.com/Ohhu/EnvBox/internal/windows/update"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

func cmdUpdate(out io.Writer, cmd command) error {
	switch cmd.name {
	case "update settings":
		return updateSettings(out, cmd.settings)
	case "update pending":
		pending, err := update.ReadPending()
		if err != nil {
			return fmt.Errorf("读取待安装记录失败：%w", err)
		}
		if pending == nil {
			_, err = fmt.Fprintln(out, "没有待安装的更新")
			return err
		}
		return encode(out, pending)
	}
	if !winsys.IsInstalled() {
		return errors.New("开发态不参与更新：请使用安装后的 EnvBox")
	}
	switch cmd.name {
	case "update check":
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		available, err := update.NewService().Check(ctx)
		return writeUpdateCheck(out, cmd.json, available, err)
	case "update download":
		return downloadUpdate(out)
	case "update install":
		return installUpdate(out)
	default:
		return errors.New("未知的更新操作")
	}
}

func writeUpdateCheck(out io.Writer, jsonOutput bool, available *update.Available, err error) error {
	if err != nil {
		if !update.IsNoOp(err) {
			return fmt.Errorf("检查更新失败：%w", err)
		}
		if jsonOutput {
			return encode(out, map[string]string{"error": apperr.User(err)})
		}
		_, err = fmt.Fprintln(out, apperr.User(err))
		return err
	}
	if jsonOutput {
		return encode(out, available)
	}
	if _, err = fmt.Fprintf(out, "发现新版本 %s（当前 %s）\n", available.Version, available.Current); err == nil && available.HTMLURL != "" {
		_, err = fmt.Fprintf(out, "  发布页 %s\n", available.HTMLURL)
	}
	return err
}

func downloadUpdate(out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	service := update.NewService()
	available, err := service.Check(ctx)
	if err != nil {
		if update.IsNoOp(err) {
			_, err = fmt.Fprintln(out, apperr.User(err))
			return err
		}
		return fmt.Errorf("检查更新失败：%w", err)
	}
	pending, err := service.Download(ctx, available)
	if err != nil {
		return fmt.Errorf("下载安装包失败：%w", err)
	}
	return encode(out, pending)
}

func installUpdate(out io.Writer) error {
	pending, err := update.ReadPending()
	if err != nil {
		return fmt.Errorf("读取待安装记录失败：%w", err)
	}
	if pending == nil {
		return errors.New("没有待安装的更新，请先执行 envbox update download")
	}
	if err = update.NewService().Install(pending); err != nil {
		return fmt.Errorf("启动安装包失败：%w", err)
	}
	_, err = fmt.Fprintf(out, "已启动 %s 安装程序。\n", pending.To)
	return err
}

func updateSettings(out io.Writer, p settingsPatch) error {
	if p.check == "" && p.skip == nil {
		current, err := settings.Read()
		if err != nil {
			return err
		}
		return encode(out, current)
	}
	var saved settings.Settings
	err := settings.Mutate(func(s *settings.Settings) error {
		if p.check != "" {
			s.Update.Check = p.check
		}
		if p.skip != nil {
			s.Update.SkippedVersion = *p.skip
		}
		saved = *s
		return nil
	})
	if err != nil {
		return fmt.Errorf("保存设置失败：%w", err)
	}
	return encode(out, saved)
}
