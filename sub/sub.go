// Package sub provides subscription server functionality for the SuperXray panel,
// including HTTP/HTTPS servers for serving subscription links and JSON configurations.
package sub

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/common"
	"github.com/superaddmin/SuperXray-gui/v2/util/trustedproxy"
	"github.com/superaddmin/SuperXray-gui/v2/web/entity"
	"github.com/superaddmin/SuperXray-gui/v2/web/global"
	"github.com/superaddmin/SuperXray-gui/v2/web/locale"
	"github.com/superaddmin/SuperXray-gui/v2/web/middleware"
	"github.com/superaddmin/SuperXray-gui/v2/web/network"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"

	"github.com/gin-gonic/gin"
)

// ErrSubscriptionTLS indicates that configured TLS credentials could not be used.
var ErrSubscriptionTLS = errors.New("invalid subscription TLS certificate or key")

// Server represents the subscription server that serves subscription links and JSON configurations.
type Server struct {
	httpServer    *http.Server
	listener      net.Listener
	listenerState atomic.Uint32

	sub            *SUBController
	settingService service.SettingService

	ctx    context.Context
	cancel context.CancelFunc
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    512 * 1024,
	}
}

// NewServer creates a new subscription server instance with a cancellable context.
func NewServer() *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		ctx:    ctx,
		cancel: cancel,
	}
}

// initRouter configures the subscription server's Gin engine, middleware,
// routes and returns the ready-to-use engine.
func (s *Server) initRouter() (*gin.Engine, error) {
	// Always run in release mode for the subscription server
	gin.DefaultWriter = io.Discard
	gin.DefaultErrorWriter = io.Discard
	gin.SetMode(gin.ReleaseMode)

	engine := gin.Default()
	if err := trustedproxy.Configure(engine); err != nil {
		return nil, err
	}
	engine.Use(middleware.DatabaseLeaseMiddleware())
	engine.Use(middleware.SecurityHeadersMiddleware())

	subDomain, err := s.settingService.GetSubDomain()
	if err != nil {
		return nil, err
	}

	if subDomain != "" {
		engine.Use(middleware.DomainValidatorMiddleware(subDomain))
	}

	LinksPath, err := s.settingService.GetSubPath()
	if err != nil {
		return nil, err
	}

	JsonPath, err := s.settingService.GetSubJsonPath()
	if err != nil {
		return nil, err
	}

	ClashPath, err := s.settingService.GetSubClashPath()
	if err != nil {
		return nil, err
	}

	subJsonEnable, err := s.settingService.GetSubJsonEnable()
	if err != nil {
		return nil, err
	}

	subClashEnable, err := s.settingService.GetSubClashEnable()
	if err != nil {
		return nil, err
	}

	routes := entity.AllSetting{
		SubEnable: true, SubPath: LinksPath,
		SubJsonEnable: subJsonEnable, SubJsonPath: JsonPath,
		SubClashEnable: subClashEnable, SubClashPath: ClashPath,
	}
	if err := routes.CheckSubscriptionSettings(); err != nil {
		return nil, err
	}
	engine.Use(func(c *gin.Context) {
		c.Set("base_path", routes.SubPath)
	})

	Encrypt, err := s.settingService.GetSubEncrypt()
	if err != nil {
		return nil, err
	}

	ShowInfo, err := s.settingService.GetSubShowInfo()
	if err != nil {
		return nil, err
	}

	RemarkModel, err := s.settingService.GetRemarkModel()
	if err != nil {
		RemarkModel = "-ieo"
	}

	SubUpdates, err := s.settingService.GetSubUpdates()
	if err != nil {
		SubUpdates = "10"
	}

	SubJsonFragment, err := s.settingService.GetSubJsonFragment()
	if err != nil {
		SubJsonFragment = ""
	}

	SubJsonNoises, err := s.settingService.GetSubJsonNoises()
	if err != nil {
		SubJsonNoises = ""
	}

	SubJsonMux, err := s.settingService.GetSubJsonMux()
	if err != nil {
		SubJsonMux = ""
	}

	SubJsonRules, err := s.settingService.GetSubJsonRules()
	if err != nil {
		SubJsonRules = ""
	}

	SubTitle, err := s.settingService.GetSubTitle()
	if err != nil {
		SubTitle = ""
	}

	SubSupportUrl, err := s.settingService.GetSubSupportUrl()
	if err != nil {
		SubSupportUrl = ""
	}

	SubProfileUrl, err := s.settingService.GetSubProfileUrl()
	if err != nil {
		SubProfileUrl = ""
	}

	SubAnnounce, err := s.settingService.GetSubAnnounce()
	if err != nil {
		SubAnnounce = ""
	}

	SubEnableRouting, err := s.settingService.GetSubEnableRouting()
	if err != nil {
		return nil, err
	}

	SubRoutingRules, err := s.settingService.GetSubRoutingRules()
	if err != nil {
		SubRoutingRules = ""
	}

	SubClashFullTemplateEnable, err := s.settingService.GetSubClashFullTemplateEnable()
	if err != nil {
		SubClashFullTemplateEnable = false
	}

	// set per-request localizer from headers/cookies
	engine.Use(locale.LocalizerMiddleware())

	g := engine.Group("/")

	s.sub = NewSUBController(
		g, routes.SubPath, routes.SubJsonPath, routes.SubClashPath, subJsonEnable, subClashEnable, Encrypt, ShowInfo, RemarkModel, SubUpdates,
		SubJsonFragment, SubJsonNoises, SubJsonMux, SubJsonRules, SubTitle, SubSupportUrl,
		SubProfileUrl, SubAnnounce, SubEnableRouting, SubRoutingRules, SubClashFullTemplateEnable).
		WithSettingService(&s.settingService)

	return engine, nil
}

// Start initializes and starts the subscription server with configured settings.
func (s *Server) Start() (err error) {
	// This is an anonymous function, no function name
	defer func() {
		if err != nil {
			if stopErr := s.Stop(); stopErr != nil {
				logger.Warning("Failed to stop subscription server after startup error:", stopErr)
			}
		}
	}()

	subEnable, err := s.settingService.GetSubEnable()
	if err != nil {
		return err
	}
	if !subEnable {
		s.listenerState.Store(uint32(global.SubscriptionDisabled))
		return nil
	}

	engine, err := s.initRouter()
	if err != nil {
		return err
	}

	certFile, err := s.settingService.GetSubCertFile()
	if err != nil {
		return err
	}
	keyFile, err := s.settingService.GetSubKeyFile()
	if err != nil {
		return err
	}
	var tlsConfig *tls.Config
	if certFile != "" || keyFile != "" {
		if certFile == "" || keyFile == "" {
			return ErrSubscriptionTLS
		}
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return ErrSubscriptionTLS
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	}
	listen, err := s.settingService.GetSubListen()
	if err != nil {
		return err
	}
	port, err := s.settingService.GetSubPort()
	if err != nil {
		return err
	}

	listenAddr := net.JoinHostPort(listen, strconv.Itoa(port))
	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return err
	}

	if tlsConfig != nil {
		subDomain, _ := s.settingService.GetSubDomain()
		listener = network.NewAutoHttpsListenerWithDomain(listener, subDomain)
		listener = tls.NewListener(listener, tlsConfig)
		logger.Info("Sub server running HTTPS on", listener.Addr())
	} else {
		logger.Info("Sub server running HTTP on", listener.Addr())
	}
	s.listener = listener

	s.httpServer = newHTTPServer(engine)
	s.listenerState.Store(uint32(global.SubscriptionListening))
	go func() {
		serveErr := s.httpServer.Serve(listener)
		s.listenerState.Store(uint32(global.SubscriptionUnavailable))
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("Sub server stopped with error:", serveErr)
		}
	}()

	return nil
}

// Stop gracefully shuts down the subscription server and closes the listener.
func (s *Server) Stop() error {
	s.listenerState.Store(uint32(global.SubscriptionUnavailable))
	s.cancel()

	var err1 error
	var err2 error
	if s.httpServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err1 = s.httpServer.Shutdown(shutdownCtx)
	}
	if s.listener != nil {
		err2 = s.listener.Close()
		if errors.Is(err2, net.ErrClosed) {
			err2 = nil
		}
	}
	return common.Combine(err1, err2)
}

// ListenerState reports the outcome of this instance's most recent listener lifecycle.
func (s *Server) ListenerState() global.SubscriptionListenerState {
	return global.SubscriptionListenerState(s.listenerState.Load())
}

// GetCtx returns the server's context for cancellation and deadline management.
func (s *Server) GetCtx() context.Context {
	return s.ctx
}
