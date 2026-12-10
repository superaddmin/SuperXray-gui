// Package main is the entry point for the SuperXray web panel application.
// It initializes the database, web server, and handles command-line operations for managing the panel.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/superaddmin/SuperXray-gui/v2/config"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/sub"
	"github.com/superaddmin/SuperXray-gui/v2/util/crypto"
	"github.com/superaddmin/SuperXray-gui/v2/util/sys"
	"github.com/superaddmin/SuperXray-gui/v2/web"
	"github.com/superaddmin/SuperXray-gui/v2/web/global"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"

	"github.com/joho/godotenv"
	"github.com/op/go-logging"
	"gorm.io/gorm"
)

func startSubscriptionServer() *sub.Server {
	server := sub.NewServer()
	global.SetSubServer(server)
	if err := server.Start(); err != nil {
		reason := "subscription configuration could not be loaded"
		var netErr *net.OpError
		switch {
		case errors.Is(err, sub.ErrSubscriptionTLS):
			reason = "TLS certificate or key is missing or invalid"
		case errors.As(err, &netErr) && netErr.Op == "listen":
			reason = "could not bind the configured address and port"
		}
		log.Printf("Subscription listener unavailable: %s. The web panel remains available.", reason)
	}
	return server
}

// runWebServer initializes and starts the web server for the SuperXray panel.
func runWebServer() {
	log.Printf("Starting %v %v", config.GetName(), config.GetVersion())

	switch config.GetLogLevel() {
	case config.Debug:
		logger.InitLogger(logging.DEBUG)
	case config.Info:
		logger.InitLogger(logging.INFO)
	case config.Notice:
		logger.InitLogger(logging.NOTICE)
	case config.Warning:
		logger.InitLogger(logging.WARNING)
	case config.Error:
		logger.InitLogger(logging.ERROR)
	default:
		log.Fatalf("Unknown log level: %v", config.GetLogLevel())
	}

	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		logger.Debug("No .env file loaded:", err)
	}

	err := service.InitDB(config.GetDBPath())
	if err != nil {
		log.Fatalf("Error initializing database: %v", err)
	}
	needsCredentials, err := hasDefaultPanelCredential()
	if err != nil {
		log.Fatalf("Error checking panel credential setup: %v", err)
	}
	if needsCredentials {
		log.Println("Panel credentials require setup; run the panel binary with setting -username <username> -password <password> before logging in.")
	}

	var server *web.Server
	server = web.NewServer()
	global.SetWebServer(server)
	err = server.Start()
	if err != nil {
		log.Fatalf("Error starting web server: %v", err)
	}

	subServer := startSubscriptionServer()

	sigCh := make(chan os.Signal, 1)
	// Trap shutdown signals
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGTERM, sys.SIGUSR1)
	for {
		sig := <-sigCh

		switch sig {
		case syscall.SIGHUP:
			logger.Info("Received SIGHUP signal. Restarting servers...")

			// --- FIX FOR TELEGRAM BOT CONFLICT (409): Stop bot before restart ---
			service.StopBot()
			// --

			err := server.Stop()
			if err != nil {
				logger.Debug("Error stopping web server:", err)
			}
			err = subServer.Stop()
			if err != nil {
				logger.Debug("Error stopping sub server:", err)
			}

			server = web.NewServer()
			global.SetWebServer(server)
			err = server.Start()
			if err != nil {
				log.Fatalf("Error restarting web server: %v", err)
			}
			log.Println("Web server restarted successfully.")

			subServer = startSubscriptionServer()
		case sys.SIGUSR1:
			logger.Info("Received USR1 signal, restarting xray-core...")
			err := server.RestartXray()
			if err != nil {
				logger.Error("Failed to restart xray-core:", err)
			}

		default:
			// --- FIX FOR TELEGRAM BOT CONFLICT (409) on full shutdown ---
			service.StopBot()
			// ------------------------------------------------------------

			if err := server.Stop(); err != nil {
				logger.Debug("Error stopping web server:", err)
			}
			if err := subServer.Stop(); err != nil {
				logger.Debug("Error stopping sub server:", err)
			}
			log.Println("Shutting down servers.")
			return
		}
	}
}

// resetSetting resets all panel settings to their default values.
func resetSetting() error {
	err := service.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("Failed to initialize database:", err)
		return err
	}

	settingService := service.SettingService{}
	err = settingService.ResetSettings()
	if err != nil {
		fmt.Println("Failed to reset settings:", err)
		return err
	} else {
		fmt.Println("Settings successfully reset.")
	}
	return nil
}

// hasDefaultPanelCredential preserves the installer's setup signal for both
// fresh databases without users and existing installations using legacy defaults.
func hasDefaultPanelCredential() (bool, error) {
	userService := service.UserService{}
	user, err := userService.GetFirstUser()
	if database.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return user.Username == "admin" && crypto.CheckPasswordHash(user.Password, "admin"), nil
}

// showSetting prints a complete snapshot after all reads have succeeded.
func showSetting(includeCert bool) error {
	settingService := service.SettingService{}
	port, err := settingService.GetPort()
	if err != nil {
		return fmt.Errorf("get current port: %w", err)
	}
	webBasePath, initializePath, err := settingService.GetBasePathInfo()
	if err != nil {
		return fmt.Errorf("get webBasePath: %w", err)
	}
	certFile, err := settingService.GetCertFile()
	if err != nil {
		return fmt.Errorf("get certificate path: %w", err)
	}
	keyFile, err := settingService.GetKeyFile()
	if err != nil {
		return fmt.Errorf("get certificate key path: %w", err)
	}
	hasDefaultCredential, err := hasDefaultPanelCredential()
	if err != nil {
		return fmt.Errorf("get current user: %w", err)
	}

	fmt.Println("current panel settings as follows:")
	if certFile == "" || keyFile == "" {
		fmt.Println("Warning: Panel is not secure with SSL")
	} else {
		fmt.Println("Panel is secure with SSL")
	}
	fmt.Println("hasDefaultCredential:", hasDefaultCredential)
	fmt.Println("port:", port)
	fmt.Println("webBasePath:", webBasePath)
	if includeCert {
		fmt.Println("initializeWebBasePath:", initializePath)
		fmt.Println("cert:", certFile)
		fmt.Println("key:", keyFile)
	}
	return nil
}

// updateTgbotEnableSts enables or disables the Telegram bot notifications based on the status parameter.
func updateTgbotEnableSts(status bool) {
	settingService := service.SettingService{}
	currentTgSts, err := settingService.GetTgbotEnabled()
	if err != nil {
		fmt.Println(err)
		return
	}
	logger.Infof("current enabletgbot status[%v],need update to status[%v]", currentTgSts, status)
	if currentTgSts != status {
		err := settingService.SetTgbotEnabled(status)
		if err != nil {
			fmt.Println(err)
			return
		} else {
			logger.Infof("SetTgbotEnabled[%v] success", status)
		}
	}
}

// updateTgbotSetting updates Telegram bot settings including token, chat ID, and runtime schedule.
func updateTgbotSetting(tgBotToken string, tgBotChatid string, tgBotRuntime string) {
	err := service.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("Error initializing database:", err)
		return
	}

	settingService := service.SettingService{}

	if tgBotToken != "" {
		err := settingService.SetTgBotToken(tgBotToken)
		if err != nil {
			fmt.Printf("Error setting Telegram bot token: %v\n", err)
			return
		}
		logger.Info("Successfully updated Telegram bot token.")
	}

	if tgBotRuntime != "" {
		err := settingService.SetTgbotRuntime(tgBotRuntime)
		if err != nil {
			fmt.Printf("Error setting Telegram bot runtime: %v\n", err)
			return
		}
		logger.Infof("Successfully updated Telegram bot runtime to [%s].", tgBotRuntime)
	}

	if tgBotChatid != "" {
		err := settingService.SetTgBotChatId(tgBotChatid)
		if err != nil {
			fmt.Printf("Error setting Telegram bot chat ID: %v\n", err)
			return
		}
		logger.Info("Successfully updated Telegram bot chat ID.")
	}
}

// updateSetting updates various panel settings including port, credentials, base path, listen IP, and two-factor authentication.
func updateSetting(port int, username string, password string, webBasePath string, listenIP string, resetTwoFactor bool) error {
	err := service.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("Database initialization failed:", err)
		return err
	}

	if port <= 0 && username == "" && password == "" && webBasePath == "" && listenIP == "" && !resetTwoFactor {
		return nil
	}
	var messages []string
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		repos := database.NewRepositories(tx)
		settings := service.NewSettingService(repos.Settings)
		if port > 0 {
			if err := settings.SetPort(port); err != nil {
				return fmt.Errorf("端口设置失败: %w", err)
			}
			messages = append(messages, fmt.Sprintf("端口设置成功: %v", port))
		}
		if username != "" || password != "" {
			users := service.NewUserService(repos.Users, *settings)
			if err := users.UpdateFirstUser(username, password); err != nil {
				return fmt.Errorf("用户名和密码更新失败: %w", err)
			}
			messages = append(messages, "用户名和密码更新成功")
		}
		if webBasePath != "" {
			if err := settings.SetBasePath(webBasePath); err != nil {
				return fmt.Errorf("设置 Web 基础路径失败: %w", err)
			}
			messages = append(messages, "Web 基础路径设置成功")
		}
		if resetTwoFactor {
			if err := settings.SetTwoFactorEnable(false); err != nil {
				return fmt.Errorf("双因素认证重置失败: %w", err)
			}
			if err := settings.SetTwoFactorToken(""); err != nil {
				return fmt.Errorf("双因素认证令牌重置失败: %w", err)
			}
			messages = append(messages, "双因素认证重置成功")
		}
		if listenIP != "" {
			if err := settings.SetListen(listenIP); err != nil {
				return fmt.Errorf("监听 IP 设置失败: %w", err)
			}
			messages = append(messages, fmt.Sprintf("监听地址 %v 设置成功", listenIP))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, message := range messages {
		fmt.Println(message)
	}
	return nil
}

// updateCert updates the SSL certificate files for the panel.
func updateCert(publicKey string, privateKey string) {
	err := service.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println(err)
		return
	}

	if (privateKey != "" && publicKey != "") || (privateKey == "" && publicKey == "") {
		settingService := service.SettingService{}
		err = settingService.SetCertFile(publicKey)
		if err != nil {
			fmt.Println("set certificate public key failed:", err)
		} else {
			fmt.Println("set certificate public key success")
		}

		err = settingService.SetKeyFile(privateKey)
		if err != nil {
			fmt.Println("set certificate private key failed:", err)
		} else {
			fmt.Println("set certificate private key success")
		}

		err = settingService.SetSubCertFile(publicKey)
		if err != nil {
			fmt.Println("set certificate for subscription public key failed:", err)
		} else {
			fmt.Println("set certificate for subscription public key success")
		}

		err = settingService.SetSubKeyFile(privateKey)
		if err != nil {
			fmt.Println("set certificate for subscription private key failed:", err)
		} else {
			fmt.Println("set certificate for subscription private key success")
		}
	} else {
		fmt.Println("both public and private key should be entered.")
	}
}

// GetCertificate displays the current SSL certificate settings if getCert is true.
func GetCertificate(getCert bool) {
	if getCert {
		settingService := service.SettingService{}
		certFile, err := settingService.GetCertFile()
		if err != nil {
			fmt.Println("get cert file failed, error info:", err)
		}
		keyFile, err := settingService.GetKeyFile()
		if err != nil {
			fmt.Println("get key file failed, error info:", err)
		}

		fmt.Println("cert:", certFile)
		fmt.Println("key:", keyFile)
	}
}

// GetListenIP displays the current panel listen IP address if getListen is true.
func GetListenIP(getListen bool) {
	if getListen {

		settingService := service.SettingService{}
		ListenIP, err := settingService.GetListen()
		if err != nil {
			log.Printf("Failed to retrieve listen IP: %v", err)
			return
		}

		fmt.Println("listenIP:", ListenIP)
	}
}

// migrateDb performs database migration operations for the SuperXray panel.
func migrateDb() {
	fmt.Println("Start migrating database...")
	err := service.InitDB(config.GetDBPath())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Migration done!")
}

// main is the entry point of the SuperXray application.
// It parses command-line arguments to run the web server, migrate database, or update settings.
func main() {
	if len(os.Args) < 2 {
		runWebServer()
		return
	}

	var showVersion bool
	flag.BoolVar(&showVersion, "v", false, "show version")

	runCmd := flag.NewFlagSet("run", flag.ExitOnError)

	settingCmd := flag.NewFlagSet("setting", flag.ExitOnError)
	var port int
	var username string
	var password string
	var webBasePath string
	var listenIP string
	var getListen bool
	var webCertFile string
	var webKeyFile string
	var tgbottoken string
	var tgbotchatid string
	var enabletgbot bool
	var tgbotRuntime string
	var reset bool
	var show bool
	var getCert bool
	var resetTwoFactor bool
	settingCmd.BoolVar(&reset, "reset", false, "Reset all settings")
	settingCmd.BoolVar(&show, "show", false, "Display current settings")
	settingCmd.IntVar(&port, "port", 0, "Set panel port number")
	settingCmd.StringVar(&username, "username", "", "Set login username")
	settingCmd.StringVar(&password, "password", "", "Set login password")
	settingCmd.StringVar(&webBasePath, "webBasePath", "", "Set base path for Panel")
	settingCmd.StringVar(&listenIP, "listenIP", "", "set panel listenIP IP")
	settingCmd.BoolVar(&resetTwoFactor, "resetTwoFactor", false, "Reset two-factor authentication settings")
	settingCmd.BoolVar(&getListen, "getListen", false, "Display current panel listenIP IP")
	settingCmd.BoolVar(&getCert, "getCert", false, "Display current certificate settings")
	settingCmd.StringVar(&webCertFile, "webCert", "", "Set path to public key file for panel")
	settingCmd.StringVar(&webKeyFile, "webCertKey", "", "Set path to private key file for panel")
	settingCmd.StringVar(&tgbottoken, "tgbottoken", "", "Set token for Telegram bot")
	settingCmd.StringVar(&tgbotRuntime, "tgbotRuntime", "", "Set cron time for Telegram bot notifications")
	settingCmd.StringVar(&tgbotchatid, "tgbotchatid", "", "Set chat ID for Telegram bot notifications")
	settingCmd.BoolVar(&enabletgbot, "enabletgbot", false, "Enable notifications via Telegram bot")

	oldUsage := flag.Usage
	flag.Usage = func() {
		oldUsage()
		fmt.Println()
		fmt.Println("Commands:")
		fmt.Println("    run            run web panel")
		fmt.Println("    migrate        migrate form other/old x-ui")
		fmt.Println("    setting        set settings")
	}

	flag.Parse()
	if showVersion {
		fmt.Println(config.GetVersion())
		return
	}

	switch os.Args[1] {
	case "run":
		err := runCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		runWebServer()
	case "migrate":
		migrateDb()
	case "setting":
		err := settingCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		if reset {
			if err = resetSetting(); err != nil {
				return
			}
		} else {
			if err = updateSetting(port, username, password, webBasePath, listenIP, resetTwoFactor); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if show {
			if err := showSetting(getCert); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if getListen {
			GetListenIP(getListen)
		}
		if getCert && !show {
			GetCertificate(getCert)
		}
		if (tgbottoken != "") || (tgbotchatid != "") || (tgbotRuntime != "") {
			updateTgbotSetting(tgbottoken, tgbotchatid, tgbotRuntime)
		}
		if enabletgbot {
			updateTgbotEnableSts(enabletgbot)
		}
	case "cert":
		err := settingCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		if reset {
			updateCert("", "")
		} else {
			updateCert(webCertFile, webKeyFile)
		}
	default:
		fmt.Println("Invalid subcommands")
		fmt.Println()
		runCmd.Usage()
		fmt.Println()
		settingCmd.Usage()
	}
}
