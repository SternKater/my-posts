package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"my-post/internal/config"
	"my-post/internal/delivery/grpc/handler"
	"my-post/internal/delivery/grpc/interceptors"
	"my-post/internal/repository/postgres"
	redisrepo "my-post/internal/repository/redis"
	"my-post/internal/service"
	"my-post/internal/tokens"
	"my-post/pkg/auth"
	posts "my-post/pkg/post"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	// Redis
	redisConnStr := cfg.RedisConnStr
	rdb := redis.NewClient(&redis.Options{
		Addr:                  redisConnStr,
		ContextTimeoutEnabled: true,
	})
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("[SERVER]: Failed to ping Redis: %v", err)
	}
	defer rdb.Close()

	// Rate Limit check
	rateLimit := cfg.RateLimit
	rateWindow := cfg.RateLimitWindowSeconds
	scriptPath := cfg.RateLimiterScriptPath
	scriptLoadTimeout := cfg.RedisScriptLoadTimeout

	rateLimiterInterceptor, err := interceptors.NewUnaryRateLimiterInterceptor(
		rdb, rateLimit, rateWindow, scriptPath, scriptLoadTimeout,
	)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create RateLimiterInterceptor: %v", err)
	}

	// DB routine
	postgresConnStr := cfg.PostgresConnStr
	postgresPool, err := pgxpool.New(ctx, postgresConnStr)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to connect to db: %v", err)
	}
	if err := postgresPool.Ping(ctx); err != nil {
		log.Fatalf("[SERVER]: DB ping error: %v", err)
	}
	defer postgresPool.Close()

	authRepository := postgres.NewAuthRepository(postgresPool)
	authRedisRepository := redisrepo.NewAuthRepository(rdb)

	// BruteForce Limit check
	bruteForceLimit := cfg.BruteForceLimit
	bruteForceWindow := cfg.BruteForceWindowSeconds
	bruteCleanupTimeout := cfg.BruteForceCleanupTimeout

	bruteForceLimiterInterceptor, err := interceptors.NewUnaryBruteForceLimiterInterceptor(
		rdb, bruteForceLimit, bruteForceWindow, scriptPath, scriptLoadTimeout, bruteCleanupTimeout,
	)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create BruteForceLimiterInterceptor: %v", err)
	}

	// JWT-token check
	jwtSecret := cfg.JWTSecret
	accessTokenTTL := cfg.AuthAccessTokenTTL

	tkMgr := tokens.NewTokenManager([]byte(jwtSecret), accessTokenTTL)
	accessTokenService := service.NewAccessTokenService(authRepository.IsSessionActive, authRedisRepository)
	tokenInterceptor, err := interceptors.NewUnaryTokenInterceptorWithService(jwtSecret, accessTokenService)
	if err != nil {
		log.Fatal(err)
	}

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			rateLimiterInterceptor.UnaryServerInterceptor,
			bruteForceLimiterInterceptor.UnaryServerInterceptor,
			tokenInterceptor.UnaryServerInterceptor,
		),
	)

	// Auth
	refreshTokenTTL := cfg.AuthRefreshTokenTTL
	refreshTokenGracePeriod := cfg.AuthRefreshTokenGracePeriod
	bcryptCost := cfg.AuthBcryptCost

	authService := service.NewAuthServiceWithRedis(
		authRepository, tkMgr, authRedisRepository,
		refreshTokenTTL, refreshTokenGracePeriod, bcryptCost,
	)
	authHandler := handler.NewAuthHandler(authService)

	auth.RegisterAuthServiceServer(grpcServer, authHandler)

	defaultPageSize := cfg.PostDefaultPageSize
	maxPageSize := cfg.PostMaxPageSize

	postRepository := postgres.NewPostRepository(postgresPool)
	postService := service.NewPostService(postRepository, int32(defaultPageSize), int32(maxPageSize))
	postHandler := handler.NewPostHandler(postService)

	posts.RegisterPostServiceServer(grpcServer, postHandler)

	grpcAddr := cfg.GRPCAddr
	lis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		log.Fatalf("Failed to listen: %v", err)
	}

	go func() {
		log.Printf("🚀[SERVER]: gRPC server is started on %s", grpcAddr)
		if err := grpcServer.Serve(lis); err != nil && err != grpc.ErrServerStopped {
			log.Fatalf("[SERVER]: Failed to serve: %v", err)
		}
	}()

	gwMux := runtime.NewServeMux()
	dialOpts := []grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}

	if err := auth.RegisterAuthServiceHandlerFromEndpoint(ctx, gwMux, grpcAddr, dialOpts); err != nil {
		log.Fatalf("[GATEWAY]: Failed to register auth gateway: %v", err)
	}
	if err := posts.RegisterPostServiceHandlerFromEndpoint(ctx, gwMux, grpcAddr, dialOpts); err != nil {
		log.Fatalf("[GATEWAY]: Failed to register post gateway: %v", err)
	}

	httpAddr := cfg.HTTPAddr
	httpServer := &http.Server{
		Addr:    httpAddr,
		Handler: gwMux,
	}

	go func() {
		log.Printf("🌐[HTTP]: HTTP gateway is started on %s", httpAddr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[HTTP]: Failed to serve: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("🛑[SERVER]: Shutdown signal received. Stopping gracefully...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("[HTTP]: Shutdown error: %v", err)
	}

	grpcServer.GracefulStop()

	log.Println("👋[SERVER]: Server successfully stopped. Bye!")
}
