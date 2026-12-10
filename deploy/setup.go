package deploy

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

//go:embed setup_preflight.sh
var preflight string

//go:embed setup.sh
var installer string

//go:embed avion.service
var service string

//go:embed setup_account.py
var accountSetup string

func Setup(args []string) error {
	mode := "install"
	if len(args) == 1 {
		switch args[0] {
		case "--help", "-h":
			fmt.Println("avion setup [--check] — install on a clean VPS or check the host without making changes (Debian 12 / Ubuntu 24.04)")
			return nil
		case "--check":
			mode = "check"
		default:
			return errors.New("usage: avion setup [--check]")
		}
	} else if len(args) != 0 {
		return errors.New("usage: avion setup [--check]")
	}
	if runtime.GOOS != "linux" {
		return errors.New("setup requires Linux with systemd")
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	lf := func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
	cmd := exec.Command("/bin/bash", "-c", lf(preflight+"\n"+installer), "avion-setup", mode, binary, lf(service), lf(accountSetup))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
