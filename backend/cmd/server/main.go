package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/robfig/cron/v3"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	apipkg "document-command-center/backend/internal/api"
	auditpkg "document-command-center/backend/internal/audit"
	configpkg "document-command-center/backend/internal/config"
	databasepkg "document-command-center/backend/internal/database"
	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	importerpkg "document-command-center/backend/internal/importer"
	settingspkg "document-command-center/backend/internal/settings"
	usersyncpkg "document-command-center/backend/internal/usersync"
)

func main() {
	checkDB := flag.Bool("check-db", false, "Check database connectivity without starting the API or running migrations")
	flag.Parse()
	logger := log.New(os.Stdout, "[docflow] ", log.LstdFlags|log.LUTC)
	if err := configpkg.LoadLocalEnvironment(); err != nil {
		if *checkDB {
			fmt.Fprintln(os.Stderr, "DATABASE_ERROR: could not load .env.local; check its format and permissions")
			os.Exit(1)
		}
		logger.Printf("local environment file could not be loaded: %v", err)
	}
	dsn := configpkg.Getenv("DB_DSN", "docflow:docflow@tcp(localhost:3307)/docflow?charset=utf8mb4&parseTime=True&loc=Local")
	if *checkDB {
		// Keep driver diagnostics from exposing connection details in the readiness output.
		mysqldriver.SetLogger(log.New(io.Discard, "", 0))
		if err := databasepkg.CheckDatabase(dsn); err != nil {
			fmt.Fprintln(os.Stderr, "DATABASE_ERROR:", err)
			os.Exit(1)
		}
		fmt.Println("DATABASE_OK")
		return
	}
	logger.Printf("database target: %s", configpkg.RedactDSN(dsn))
	var db *gorm.DB
	var err error
	for attempt := 1; attempt <= 30; attempt++ {
		db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{})
		if err == nil {
			if sqlDB, pingErr := db.DB(); pingErr == nil && sqlDB.Ping() == nil {
				break
			} else if pingErr != nil {
				err = pingErr
			} else {
				err = errors.New("database ping failed")
			}
		}
		logger.Printf("database is not ready (attempt %d/30): %v", attempt, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		panic(fmt.Errorf("connect database: %w", err))
	}
	if err := databasepkg.MigrateDatabase(db); err != nil {
		panic(fmt.Errorf("migrate database: %w", err))
	}
	if err := directorypkg.TidyAppointmentNames(db); err != nil {
		logger.Printf("tidy appointment names: %v", err)
	}
	if err := directorypkg.SyncPositionHolders(db); err != nil {
		logger.Printf("sync position holders: %v", err)
	}
	if err := documentpkg.BackfillIssuingUnits(db); err != nil {
		logger.Printf("backfill issuing units: %v", err)
	}
	if err := directorypkg.RefreshPendingMatches(db); err != nil {
		logger.Printf("refresh pending matches: %v", err)
	}
	// เอกสารที่ค้างเพราะมีแต่ชื่อคนนอกคณะ ยืนยันได้ตามกฎใหม่ ถ้าเปิดยืนยันอัตโนมัติไว้
	if _, err := documentpkg.AutoConfirmPendingIfEnabled(db); err != nil {
		logger.Printf("auto-confirm pending at startup: %v", err)
	}

	ocrConfig := settingspkg.LoadOCRAPIConfigFromEnv()
	processor := documentpkg.NewDocumentProcessor(db, logger, ocrConfig)
	// Recover must run before anything can Enqueue: it resets rows still marked
	// EXTRACTING/PREPARING from a previous process, which would otherwise hit
	// documents this process is already working on.
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	defer stopWorkers()
	processor.Start(workerCtx)
	processor.Recover()
	userSync := usersyncpkg.NewUserSyncService(db, logger)
	logger.Printf("external users endpoint: %s (api key configured=%t)", userSync.BaseURL, strings.TrimSpace(userSync.APIKey) != "")
	location := configpkg.LoadTimezone(configpkg.Getenv("USER_SYNC_TZ", "Asia/Bangkok"), logger)
	folderImporter := importerpkg.NewFolderImporter(db, processor, logger)
	if imported, importErr := folderImporter.ScanIfDue(context.Background()); importErr != nil {
		logger.Printf("initial folder import failed: %v", importErr)
	} else if imported > 0 {
		logger.Printf("initial folder import completed: imported=%d", imported)
	}
	driveImporter, driveErr := importerpkg.NewGoogleDriveImporter(db, logger)
	if driveErr != nil {
		logger.Printf("Google Drive sync disabled: %v", driveErr)
	} else if driveImporter != nil {
		go importerpkg.RunGoogleDriveSync(driveImporter, logger, "initial")
	}
	go importerpkg.RunDriveOCRQueue(db, processor, logger)
	scheduler := cron.New(cron.WithLocation(location), cron.WithChain(cron.DelayIfStillRunning(cron.DefaultLogger), cron.Recover(cron.DefaultLogger)))
	if _, err := scheduler.AddFunc(configpkg.Getenv("USER_SYNC_CRON", "0 5 * * *"), func() {
		result, syncErr := userSync.SyncUsers(context.Background(), auditpkg.AuditSystemUser("user-sync"))
		if syncErr != nil {
			logger.Printf("scheduled user sync failed: %v", syncErr)
			return
		}
		logger.Printf("scheduled user sync completed: fetched=%d created=%d updated=%d unchanged=%d", result.Fetched, result.Created, result.Updated, result.Unchanged)
	}); err != nil {
		panic(fmt.Errorf("configure user sync schedule: %w", err))
	}
	if _, err := scheduler.AddFunc(configpkg.Getenv("EXPIRY_CRON", "10 5 * * *"), func() {
		documentpkg.RefreshExpiryNotifications(db, logger)
	}); err != nil {
		panic(fmt.Errorf("configure expiry notification schedule: %w", err))
	}
	// Ticks every minute; the interval itself comes from the OCR settings page.
	if _, err := scheduler.AddFunc(configpkg.Getenv("IMPORT_CRON", "* * * * *"), func() {
		imported, importErr := folderImporter.ScanIfDue(context.Background())
		if importErr != nil {
			logger.Printf("scheduled folder import failed: %v", importErr)
			return
		}
		if imported > 0 {
			logger.Printf("scheduled folder import completed: imported=%d", imported)
		}
	}); err != nil {
		panic(fmt.Errorf("configure folder import schedule: %w", err))
	}
	if _, err := scheduler.AddFunc("* * * * *", processor.Sweep); err != nil {
		panic(fmt.Errorf("schedule sweep: %w", err))
	}
	if driveImporter != nil {
		if _, err := scheduler.AddFunc("* * * * *", func() {
			importerpkg.RunGoogleDriveSync(driveImporter, logger, "scheduled")
		}); err != nil {
			panic(fmt.Errorf("configure Google Drive sync schedule: %w", err))
		}
	}
	if _, err := scheduler.AddFunc("* * * * *", func() { importerpkg.RunDriveOCRQueue(db, processor, logger) }); err != nil {
		panic(fmt.Errorf("configure Drive processing queue: %w", err))
	}
	documentpkg.RefreshExpiryNotifications(db, logger)
	scheduler.Start()
	defer scheduler.Stop()

	router := apipkg.NewAPIRouter(apipkg.APIRouteDeps{DB: db, Processor: processor, OCRConfig: ocrConfig, UserSync: userSync, DriveImporter: driveImporter})
	port := configpkg.Getenv("PORT", "8080")
	_ = router.Run(":" + port)
}
