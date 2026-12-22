//go:build linux && amd64

package main

import (
	"context"
	"embed"
	"log"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/shabayekdes/geargeeks/internal/app"
	"github.com/shabayekdes/geargeeks/internal/contracts"
)

//go:embed all:frontend/dist
var assets embed.FS

const shutdownTimeout = 5 * time.Second

func init() {
	application.RegisterEvent[contracts.ScanProgressEvent](contracts.EventNameScanProgress)
	application.RegisterEvent[contracts.ScanTerminalEvent](contracts.EventNameScanTerminal)
}

func main() {
	scanService, scanLifecycle := app.NewLinuxScanApp()
	volumeService := app.NewLinuxVolumeService()
	largestFilesService := app.NewLargestFilesService(scanService)
	directoryInsightsService := app.NewDirectoryInsightsService(scanService)

	desktopApp := application.New(application.Options{
		Name:        "GearGeeks",
		Description: "Read-only Linux storage scanner desktop application",
		Services: []application.Service{
			application.NewService(scanService),
			application.NewService(volumeService),
			application.NewService(largestFilesService),
			application.NewService(directoryInsightsService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		OnShutdown: func() {
			ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()
			if err := scanLifecycle.Shutdown(ctx); err != nil {
				log.Printf("geargeeks shutdown warning: %v", err)
			}
		},
	})

	scanLifecycle.SetEventEmitter(desktopApp.Event)

	desktopApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "GearGeeks",
		Width:            1080,
		Height:           720,
		BackgroundColour: application.NewRGB(11, 15, 23),
		URL:              "/",
	})

	if err := desktopApp.Run(); err != nil {
		log.Fatal(err)
	}
}
