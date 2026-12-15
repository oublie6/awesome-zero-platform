package bootstrap

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/oublie6/awesome-zero-platform/server/apps/app-api/internal/adminhttp"
	"github.com/oublie6/awesome-zero-platform/server/apps/app-api/internal/config"
	"github.com/oublie6/awesome-zero-platform/server/apps/app-api/internal/handler"
	"github.com/oublie6/awesome-zero-platform/server/apps/app-api/internal/securityhttp"
	"github.com/oublie6/awesome-zero-platform/server/apps/app-api/internal/svc"
	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/foundation/httpmiddleware"
	"github.com/oublie6/awesome-zero-platform/server/foundation/kafka"
	"github.com/oublie6/awesome-zero-platform/server/foundation/nacos"
	"github.com/oublie6/awesome-zero-platform/server/foundation/observability"
	"github.com/oublie6/awesome-zero-platform/server/foundation/readiness"
	"github.com/oublie6/awesome-zero-platform/server/foundation/resources"
	platformresponse "github.com/oublie6/awesome-zero-platform/server/foundation/response"
	"github.com/oublie6/awesome-zero-platform/server/platform/admin"
	"github.com/oublie6/awesome-zero-platform/server/platform/admin/mysqlstore"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/identityprovider"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/jwthmac"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/redissession"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz/adapter/casbinmysql"
	"github.com/oublie6/awesome-zero-platform/server/platform/identity"
	"github.com/oublie6/awesome-zero-platform/server/platform/realtime"
	"github.com/zeromicro/go-zero/rest"
	restrouter "github.com/zeromicro/go-zero/rest/router"
)

var (
	openMySQL = database.Open
	openRedis = cache.Open
)

type App struct {
	Config    config.Config
	server    *rest.Server
	mysql     database.Handle
	redis     cache.Handle
	authz     *casbinmysql.Engine
	realtime  *realtime.Hub
	stopOnce  sync.Once
	owned     *resources.Resources
	registrar *nacos.Registrar
}

func New(configFile string) (*App, error) {
	return NewWithKafkaHandlers(configFile, nil)
}

// NewWithKafkaHandlers explicitly binds business handlers after application
// dependencies are assembled. The standalone platform has no implicit handler.
func NewWithKafkaHandlers(configFile string, bind func(*svc.ServiceContext) (map[string]kafka.Handler, error)) (*App, error) {
	ctx := context.Background()

	cfg, err := config.Load(configFile)
	if err != nil {
		return nil, fmt.Errorf("load config %q: %w", configFile, err)
	}

	cfg.Prepare()
	cfg.Realtime.Prepare()
	if err := cfg.ApplyEnvironment(); err != nil {
		return nil, fmt.Errorf("apply environment configuration: %w", err)
	}
	resourceSpec, bindings, err := cfg.ResolveResources()
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config %q: %w", configFile, err)
	}
	if err := cfg.Realtime.Validate(); err != nil {
		return nil, fmt.Errorf("validate realtime config %q: %w", configFile, err)
	}
	if cfg.Realtime.Enabled && !cfg.Authentication.Enabled {
		return nil, fmt.Errorf("realtime transport requires authentication")
	}

	platformresponse.InstallHTTPHandlers()

	var metrics *observability.Metrics
	metricsMiddleware := func(next http.Handler) http.Handler { return next }
	if cfg.Observability.Metrics.Enabled {
		metrics = observability.NewMetrics(cfg.Observability.Metrics.Namespace)
		metricsMiddleware = metrics.Middleware
	}

	router := httpmiddleware.WrapRouter(
		restrouter.NewRouter(),
		httpmiddleware.RequestID(httpmiddleware.RequestIDConfig{HeaderName: cfg.HTTP.RequestID.HeaderName, MaxLength: cfg.HTTP.RequestID.MaxLength}),
		httpmiddleware.AccessLog(),
		httpmiddleware.Recovery(),
		metricsMiddleware,
		httpmiddleware.SecurityHeaders(httpmiddleware.SecurityHeadersConfig{
			ContentTypeOptions: cfg.HTTP.SecurityHeaders.ContentTypeOptions,
			FrameOptions:       cfg.HTTP.SecurityHeaders.FrameOptions,
			ReferrerPolicy:     cfg.HTTP.SecurityHeaders.ReferrerPolicy,
		}),
		httpmiddleware.CORS(httpmiddleware.CORSConfig{
			Enabled:          cfg.HTTP.CORS.Enabled,
			AllowedOrigins:   cfg.HTTP.CORS.AllowedOrigins,
			AllowedMethods:   cfg.HTTP.CORS.AllowedMethods,
			AllowedHeaders:   cfg.HTTP.CORS.AllowedHeaders,
			ExposedHeaders:   cfg.HTTP.CORS.ExposedHeaders,
			AllowCredentials: cfg.HTTP.CORS.AllowCredentials,
		}),
		httpmiddleware.BodyLimit(cfg.HTTP.MaxBodyBytes),
	)

	server, err := rest.NewServer(cfg.RestConf, rest.WithRouter(router))
	if err != nil {
		return nil, fmt.Errorf("create rest server: %w", err)
	}

	owned, err := resources.Open(ctx, resourceSpec, bindings, resources.Openers{MySQL: openMySQL, Redis: openRedis})
	if err != nil {
		return nil, err
	}
	mysqlResource, err := owned.MySQLHandle(bindings.Database)
	if err != nil {
		_ = owned.Close()
		return nil, err
	}
	redisClient, err := owned.RedisHandle(bindings.SessionRedis)
	if err != nil {
		_ = owned.Close()
		return nil, err
	}
	cacheConfig := resourceSpec.Redis[bindings.CacheRedis]
	modelRedis, err := owned.RedisHandle(bindings.CacheRedis)
	if err != nil {
		_ = owned.Close()
		return nil, err
	}

	var authorizationEngine *casbinmysql.Engine
	var realtimeHub *realtime.Hub
	closeResources := func() {
		if realtimeHub != nil {
			_ = realtimeHub.Close(context.Background())
		}
		if authorizationEngine != nil {
			_ = authorizationEngine.Close()
		}
		_ = owned.Close()
	}

	if metrics != nil {
		if err := metrics.RegisterRedisPool(redisClient.Client()); err != nil {
			closeResources()
			return nil, fmt.Errorf("register Redis pool metrics: %w", err)
		}
	}

	checker := readiness.New(cfg.Readiness.Timeout, owned.RequiredProbes()...)

	svcCtx := svc.NewServiceContext(cfg, mysqlResource, redisClient, checker)
	svcCtx.Metrics = metrics
	svcCtx.Resources = owned

	var identityModelCache *cache.ModelCache
	if mysqlResource.DB() != nil {
		identityModelCache, err = cache.NewModelCache(cacheConfig, "identity:account", identity.ErrAccountNotFound, modelRedis.Client())
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize identity model cache: %w", err)
		}
		svcCtx.Identity = identity.NewServiceWithCache(mysqlResource, identityModelCache)
	}

	var sessionAdmin authn.SessionAdministrator
	if cfg.Authentication.Enabled {
		codec, err := jwthmac.New(cfg.Authentication.AccessTokenSecret, cfg.Authentication.Issuer)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize access token codec: %w", err)
		}
		sessionStore, err := redissession.New(redisClient.Client(), cfg.Authentication.SessionKeyPrefix)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize session store: %w", err)
		}
		authentication, err := authn.NewService(
			identityprovider.New(svcCtx.Identity),
			codec,
			sessionStore,
			authn.Config{AccessTTL: cfg.Authentication.AccessTTL, RefreshTTL: cfg.Authentication.RefreshTTL},
		)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize authentication service: %w", err)
		}
		svcCtx.Authn = authentication
		svcCtx.SessionAdmin = sessionStore
		sessionAdmin = sessionStore
	}

	if cfg.Realtime.Enabled {
		var realtimeMetrics realtime.Metrics
		if metrics != nil {
			realtimeMetrics, err = realtime.NewPrometheusMetrics(metrics.Registerer(), cfg.Observability.Metrics.Namespace)
			if err != nil {
				closeResources()
				return nil, fmt.Errorf("initialize realtime metrics: %w", err)
			}
		}
		realtimeHub, err = realtime.New(cfg.Realtime, realtimeAuthenticator{service: svcCtx.Authn}, realtimeMetrics)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize realtime transport: %w", err)
		}
		svcCtx.Realtime = realtimeHub
	}

	var authorizationAdmin authz.Administrator
	var adminStore *mysqlstore.Store
	if cfg.Authorization.Enabled {
		adminStore, err = mysqlstore.New(mysqlResource.DB())
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize admin role catalog: %w", err)
		}
		authorizationEngine, err = casbinmysql.NewClustered(
			mysqlResource.DB(),
			redisClient.Client(),
			casbinmysql.ClusterConfig{
				Enabled:        cfg.Authorization.Cluster.Enabled,
				InstanceID:     cfg.Authorization.Cluster.InstanceID,
				Channel:        cfg.Authorization.Cluster.Channel,
				PollInterval:   cfg.Authorization.Cluster.PollInterval,
				PublishTimeout: cfg.Authorization.Cluster.PublishTimeout,
				ReloadTimeout:  cfg.Authorization.Cluster.ReloadTimeout,
			},
		)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize casbin authorization: %w", err)
		}
		if err := authorizationEngine.Start(ctx); err != nil {
			closeResources()
			return nil, fmt.Errorf("start casbin authorization synchronization: %w", err)
		}
		checker.AddProbe(authorizationEngine)

		authorizationCoordinator, err := casbinmysql.NewCoordinator(authorizationEngine, adminStore)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize authorization policy coordinator: %w", err)
		}
		authorization, err := authz.NewService(authorizationCoordinator, authorizationCoordinator)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize authorization service: %w", err)
		}
		svcCtx.Authz = authorization
		svcCtx.Authorizer = authorization
		svcCtx.AuthzAdmin = authorizationCoordinator
		authorizationAdmin = authorizationCoordinator
	}

	if cfg.Admin.Enabled {
		adminService, err := admin.NewService(
			svcCtx.Identity,
			authorizationAdmin,
			sessionAdmin,
			adminStore,
			admin.Config{BootstrapToken: cfg.Admin.BootstrapToken},
		)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("initialize admin service: %w", err)
		}
		svcCtx.Admin = adminService
	}

	handler.RegisterHandlers(server, svcCtx)
	securityhttp.Register(server, svcCtx)
	adminhttp.Register(server, svcCtx)
	if realtimeHub != nil {
		server.AddRoutes([]rest.Route{{Method: http.MethodGet, Path: cfg.Realtime.Path, Handler: realtimeHub.Handler().ServeHTTP}})
	}
	if metrics != nil {
		server.AddRoutes([]rest.Route{{Method: http.MethodGet, Path: cfg.Observability.Metrics.Path, Handler: metrics.Handler().ServeHTTP}})
	}

	var consumers map[string]kafka.Handler
	if bind != nil {
		consumers, err = bind(svcCtx)
		if err != nil {
			closeResources()
			return nil, fmt.Errorf("bind Kafka consumer handlers failed")
		}
	}

	var registrar *nacos.Registrar
	if bindings.Registration.Enabled() {
		registry, err := owned.Nacos(bindings.Registration.Nacos)
		if err != nil {
			closeResources()
			return nil, err
		}
		host := cfg.Host
		if host == "0.0.0.0" || host == "" {
			host = "127.0.0.1"
		} else if host == "::" {
			host = "::1"
		}
		// Advertise only after the actual listener and readiness endpoint work.
		// This first registration mode is for plain HTTP REST listeners.
		if cfg.CertFile != "" || cfg.KeyFile != "" {
			closeResources()
			return nil, fmt.Errorf("Nacos registration requires a plain HTTP REST listener")
		}
		healthURL := "http://" + net.JoinHostPort(host, strconv.Itoa(cfg.Port)) + "/health/ready"
		probeClient := &http.Client{
			Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
			Timeout:   cfg.Readiness.Timeout + time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		registrar, err = registry.NewRegistrar(bindings.Registration, func(ctx context.Context) bool {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
			if err != nil {
				return false
			}
			resp, err := probeClient.Do(req)
			if err != nil {
				return false
			}
			resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		})
		if err != nil {
			closeResources()
			return nil, err
		}
	}

	if err := owned.StartConsumers(ctx, consumers, metrics.Registerer(), cfg.Observability.Metrics.Namespace); err != nil {
		if registrar != nil {
			_ = registrar.Close()
		}
		closeResources()
		return nil, err
	}

	return &App{
		Config:    cfg,
		server:    server,
		mysql:     mysqlResource,
		redis:     redisClient,
		authz:     authorizationEngine,
		realtime:  realtimeHub,
		owned:     owned,
		registrar: registrar,
	}, nil
}

func (a *App) Start() {
	fmt.Printf("Starting server at %s:%d...\n", a.Config.Host, a.Config.Port)
	if a.registrar != nil {
		a.registrar.Start()
	}
	a.server.Start()
}

func (a *App) Stop() {
	if a == nil || a.server == nil {
		return
	}
	a.stopOnce.Do(func() {
		if a.registrar != nil {
			if err := a.registrar.Close(); err != nil {
				fmt.Println("Nacos deregistration failed; closing ephemeral SDK session")
			}
		}
		if err := a.owned.StopConsumers(context.Background()); err != nil {
			fmt.Println("Kafka consumer drain incomplete; dependent resources retained until process exit")
			return
		}
		if a.realtime != nil {
			_ = a.realtime.Close(context.Background())
		}
		a.server.Stop()
		if a.authz != nil {
			_ = a.authz.Close()
		}
		_ = a.owned.Close()
	})
}

type realtimeAuthenticator struct {
	service *authn.Service
}

func (a realtimeAuthenticator) Authenticate(ctx context.Context, rawToken string) (realtime.Identity, error) {
	if a.service == nil {
		return realtime.Identity{}, realtime.ErrAuthenticationFailed
	}
	authentication, err := a.service.AuthenticateAccess(ctx, rawToken)
	if err != nil {
		return realtime.Identity{}, realtime.ErrAuthenticationFailed
	}
	return realtime.Identity{
		AccountID:   authentication.Principal.AccountID,
		SessionID:   authentication.SessionID,
		DisplayName: authentication.Principal.DisplayName,
	}, nil
}

// ValidateSession is invoked for each inbound application envelope and
// immediately before every outbound frame. It checks current Redis session,
// current account status, and any binding/password credential revision.
// No raw bearer is retained on WebSocket connections.
func (a realtimeAuthenticator) ValidateSession(ctx context.Context, id realtime.Identity) error {
	if a.service == nil || id.SessionID == "" || id.AccountID == "" {
		return realtime.ErrAuthenticationFailed
	}
	if err := a.service.ValidateRealtimeSession(ctx, id.SessionID, id.AccountID); err != nil {
		return fmt.Errorf("%w: session no longer active", realtime.ErrAuthenticationFailed)
	}
	return nil
}

type namedProbe struct {
	name   string
	handle interface{ Ping(context.Context) error }
}

func (n namedProbe) Name() string { return n.name }
func (n namedProbe) Ping(ctx context.Context) error {
	return n.handle.Ping(ctx)
}
