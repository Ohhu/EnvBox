//go:build windows

package main

import (
	"errors"
	"strings"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/appenv"
)

var errExecHelp = errors.New("请求 exec 帮助")

func parseExec(args []string) (appenv.ExecuteOptions, []string, error) {
	var options appenv.ExecuteOptions
	delimited := false
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && !delimited {
		flag := args[0]
		args = args[1:]
		switch flag {
		case "--":
			delimited = true
		case "--help", "-h":
			return options, nil, errExecHelp
		case "--login", "-l":
			if options.Login {
				return options, nil, errors.New("--login 只能指定一次")
			}
			options.Login = true
		case "--secret-stdin":
			if len(args) > 0 && isHelp(args[0]) {
				return options, nil, errExecHelp
			}
			if options.SecretStdin != nil {
				return options, nil, errors.New("--secret-stdin 只能指定一次")
			}
			if len(args) == 0 || !model.IsValidKey(args[0]) {
				return options, nil, errors.New("--secret-stdin 需要合法的变量名")
			}
			options.SecretStdin = &args[0]
			args = args[1:]
		default:
			return options, nil, errors.New("未知的 exec 选项")
		}
	}
	if options.SecretStdin != nil && !delimited {
		return options, nil, errors.New("--secret-stdin KEY 后需要用 -- 分隔目标程序")
	}
	if len(args) == 0 || args[0] == "" {
		return options, nil, errors.New("缺少目标程序")
	}
	return options, args, nil
}
