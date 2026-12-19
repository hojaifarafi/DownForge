package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"downforge/internal/api"
	"downforge/internal/config"
	"downforge/internal/db"
	"downforge/internal/downloader"
	"downforge/internal/service"
)

func main() {
	// Parse CLI flags
	portFlag := flag.Int("port", 0, "HTTP server port (default 27490)")
	hostFlag := flag.String("host", "", "HTTP server host (default 0.0.0.0)")
	dirFlag := flag.String("dir", "", "Download directory")
	dbFlag := flag.String("db", "", "SQLite database path")
	serviceCmd := flag.String("service", "", "Service action: install, uninstall, status")
	flag.Parse()

	// Handle service commands
	if *serviceCmd != "" {
		switch *serviceCmd {
		case "install":
			fmt.Println("Installing DownForge systemd service...")
			if err := service.InstallLinuxService(); err != nil {
				log.Fatalf("Failed to install service: %v", err)
			}
			fmt.Println("DownForge service installed and started successfully!")
			return
		case "uninstall":
			fmt.Println("Uninstalling DownForge systemd service...")
			if err := service.UninstallLinuxService(); err != nil {
				log.Fatalf("Failed to uninstall service: %v", err)
			}
			fmt.Println("DownForge service removed successfully.")
			return
		default:
			log.Fatalf("Unknown service command: %s (supported: install, uninstall)", *serviceCmd)
		}
	}

	// Load configuration
	cfg := config.LoadConfig()
	if *portFlag > 0 {
		cfg.Port = *portFlag
	}
	if *hostFlag != "" {
		cfg.Host = *hostFlag
	}
	if *dirFlag != "" {
		cfg.DownloadDir = *dirFlag
	}
	if *dbFlag != "" {
		cfg.DBPath = *dbFlag
	}

	// Initialize SQLite Database
	database, err := db.InitDB(cfg.DBPath)
	if err != nil {
		log.Fatalf("Failed to initialize SQLite database: %v", err)
	}
	defer database.Close()
	log.Printf("[DB] Connected to SQLite database at: %s", cfg.DBPath)

	repo := db.NewRepository(database)

	// Initialize WebSocket Hub
	wsHub := api.NewWSHub()
	go wsHub.Run()

	// Initialize Download Manager
	mgr, err := downloader.NewManager(cfg, repo)
	if err != nil {
		log.Fatalf("Failed to initialize download manager: %v", err)
	}
	defer mgr.Stop()

	// Connect Download Manager real-time events to WebSocket broadcast
	mgr.RegisterBroadcaster(func(event string, payload any) {
		wsHub.Broadcast(event, payload)
	})

	// Start Download Manager loops
	mgr.Start()
	log.Printf("[Manager] Download Manager active (Download dir: %s)", cfg.DownloadDir)

	// Determine static assets directory for React UI
	staticDir := findStaticDir()
	log.Printf("[Web] Serving UI from: %s", staticDir)

	// Setup Chi HTTP Router
	handler := api.NewHandler(mgr, cfg, wsHub)
	router := api.SetupRouter(handler, wsHub, staticDir)

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	server := &http.Server{
		Addr:         addr,
		Handler:      router,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// Start server in background
	go func() {
		fmt.Println("==================================================")
		fmt.Printf("⚡ DownForge Download Manager is running!\n")
		fmt.Printf("   Web UI:      http://localhost:%d\n", cfg.Port)
		fmt.Printf("   API Base:    http://localhost:%d/api\n", cfg.Port)
		fmt.Printf("   WebSocket:   ws://localhost:%d/ws\n", cfg.Port)
		fmt.Printf("   Downloads:   %s\n", cfg.DownloadDir)
		fmt.Println("==================================================")

		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server failed: %v", err)
		}
	}()

	// Graceful shutdown on SIGINT or SIGTERM
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down DownForge server gracefully...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Printf("Server shutdown forced: %v", err)
	}

	log.Println("DownForge server exited.")
}

func findStaticDir() string {
	// 1. Current working directory ./web/dist
	candidates := []string{
		"web/dist",
		"./web/dist",
		"dist",
	}

	// 2. Relative to executable location (resolving symlinks such as /usr/bin/downforge -> /opt/downforge/downforge)
	if execPath, err := os.Executable(); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(execPath); symErr == nil {
			execPath = resolved
		}
		execDir := filepath.Dir(execPath)
		candidates = append(candidates,
			filepath.Join(execDir, "web", "dist"),
			filepath.Join(execDir, "dist"),
		)
	}

	// 3. Standard Linux /opt installation path
	candidates = append(candidates, "/opt/downforge/web/dist")

	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}

	// Fallback
	abs, _ := filepath.Abs("web/dist")
	return abs
}
