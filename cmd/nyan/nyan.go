package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"
	"github.com/commojun/nyanbot/internal/apps/alarm"
	"github.com/commojun/nyanbot/internal/apps/anniversary"
	"github.com/commojun/nyanbot/internal/apps/hello"
	"github.com/commojun/nyanbot/internal/apps/weather"
	"github.com/commojun/nyanbot/internal/config"
	"github.com/commojun/nyanbot/internal/handler"
	"github.com/commojun/nyanbot/internal/linebot"
	"github.com/commojun/nyanbot/internal/masterdata"
)

// version: GoReleaser がビルド時に -X main.version で埋め込む
var version = "dev"

// CLI: サブコマンドごとに必要な設定だけを持たせる
type CLI struct {
	Server      ServerCmd      `cmd:"" help:"Start HTTP server"`
	Hello       HelloCmd       `cmd:"" help:"Send hello message"`
	Alarm       AlarmCmd       `cmd:"" help:"Run alarm checker"`
	Anniversary AnniversaryCmd `cmd:"" help:"Run anniversary checker"`
	Weather     WeatherCmd     `cmd:"" help:"Send weather forecast"`
}

// ServerCmd: HTTP サーバーを起動
type ServerCmd struct {
	config.Config `embed:""`
}

func (cmd *ServerCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := masterdata.Initialize(ctx, cmd.Config); err != nil {
		return err
	}

	srv, err := handler.NewServer(cmd.Config, version)
	if err != nil {
		return err
	}

	return srv.Start(ctx)
}

// HelloCmd: テスト用 hello メッセージを送信
type HelloCmd struct {
	config.Config `embed:""`
}

func (cmd *HelloCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := masterdata.Initialize(ctx, cmd.Config); err != nil {
		return err
	}

	bot, err := linebot.New(cmd.Config)
	if err != nil {
		return err
	}

	h := hello.New(bot)
	return h.Say(ctx)
}

// AlarmCmd: アラームチェッカーを実行
type AlarmCmd struct {
	config.Config `embed:""`
}

func (cmd *AlarmCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := masterdata.Initialize(ctx, cmd.Config); err != nil {
		return err
	}

	bot, err := linebot.New(cmd.Config)
	if err != nil {
		return err
	}

	alm := alarm.New(cmd.Config, bot)
	return alm.Run(ctx)
}

// AnniversaryCmd: 記念日チェッカーを実行
type AnniversaryCmd struct {
	config.Config `embed:""`
}

func (cmd *AnniversaryCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := masterdata.Initialize(ctx, cmd.Config); err != nil {
		return err
	}

	bot, err := linebot.New(cmd.Config)
	if err != nil {
		return err
	}

	anniv := anniversary.New(bot)
	return anniv.Run(ctx)
}

// WeatherCmd: 天気予報をデフォルトルームに送信する
type WeatherCmd struct {
	config.Config `embed:""`
}

func (cmd *WeatherCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	bot, err := linebot.New(cmd.Config)
	if err != nil {
		return err
	}

	const cityID = "140010" // 横浜
	msg, err := weather.Fetch(ctx, cityID)
	if err != nil {
		return err
	}

	return bot.TextMessage(ctx, msg)
}

func main() {
	var cli CLI
	kongCtx := kong.Parse(&cli)
	err := kongCtx.Run(&cli)
	if errors.Is(err, context.Canceled) {
		log.Println("received shutdown signal, exiting normally")
		return
	}
	kongCtx.FatalIfErrorf(err)
}
