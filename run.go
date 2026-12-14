package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/whoisGray/vpnban/pkg/engine"
)

func runNord(o engine.NordOpts) error {
	if !o.Saw["json"] {
		o.JSONPath = "nord-results.json"
	}
	if !o.Saw["csv"] {
		o.CSVPath = "nord-results.csv"
	}
	if !o.Saw["xlsx"] {
		o.XLSXPath = "nord-results.xlsx"
	}
	if !o.Saw["nord-username"] {
		o.Username = os.Getenv("VPNBAN_NORD_USERNAME")
	}
	if !o.Saw["nord-password"] {
		o.Password = os.Getenv("VPNBAN_NORD_PASSWORD")
	}
	if o.MaxServers < 0 {
		return errors.New("-max-servers must be 0 or greater")
	}
	if (o.Username == "") != (o.Password == "") {
		return errors.New("both NordVPN service username and password are required for mobileconfig")
	}
	if o.Username != "" {
		if o.MobileconfigPath == "" {
			return errors.New("mobileconfig output path cannot be empty")
		}
		paths := []string{o.InputPath}
		if o.InputPath == "" {
			paths = append(paths, o.JSONPath, o.CSVPath, o.XLSXPath)
		}
		out, err := filepath.Abs(o.MobileconfigPath)
		if err != nil {
			return err
		}
		for _, p := range paths {
			if p != "" {
				other, err := filepath.Abs(p)
				if err != nil {
					return err
				}
				if out == other {
					return errors.New("mobileconfig output must differ from input and report paths")
				}
			}
		}
	}
	if o.InputPath != "" {
		if o.Username == "" {
			return errors.New("NordVPN service username and password are required for mobileconfig")
		}
		rows, err := readNordProfileJSON(o.InputPath)
		if err != nil {
			return err
		}
		return writeNordMobileconfig(o.MobileconfigPath, rows, o.Username, o.Password, o.PrefixConfig, o.MaxServers)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	result, err := engine.ScanNord(ctx, o)
	if err != nil {
		return err
	}
	rows, err := result.Write(o.JSONPath, o.CSVPath, o.XLSXPath, false)
	if err != nil {
		return err
	}
	if o.Username != "" {
		return writeNordMobileconfig(o.MobileconfigPath, rows, o.Username, o.Password, o.PrefixConfig, o.MaxServers)
	}
	return nil
}
