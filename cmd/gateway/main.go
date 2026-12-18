package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc/credentials/insecure"

	"my-post/internal/delivery/grpc/handler"
	"my-post/internal/delivery/grpc/interceptors"
	"my-post/internal/repository/postgres"
	"my-post/internal/service"
	"my-post/internal/tokens"
	"my-post/pkg/auth"
	posts "my-post/pkg/post"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Redis
	redisConnStr := mustHaveEnv("REDIS_CONN_STR")
	rdb := redis.NewClient(&redis.Options{Addr: redisConnStr})
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("[SERVER]: Failed to ping Redis: %v", err)
	}
	defer rdb.Close()

	// Rate Limit check
	rateLimit := mustHaveEnvInt("RATE_LIMIT")
	rateWindow := mustHaveEnvInt("RATE_LIMIT_WINDOW_SECONDS")
	scriptPath := mustHaveEnv("RATE_LIMITER_SCRIPT_PATH")
	scriptLoadTimeout := mustHaveEnvDuration("REDIS_SCRIPT_LOAD_TIMEOUT")

	rateLimiterInterceptor, err := interceptors.NewUnaryRateLimiterInterceptor(
		rdb, rateLimit, rateWindow, scriptPath, scriptLoadTimeout,
	)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create RateLimiterInterceptor: %v", err)
	}

	// BruteForce Limit check
	bruteForceLimit := mustHaveEnvInt("BRUTE_FORCE_LIMIT")
	bruteForceWindow := mustHaveEnvInt("BRUTE_FORCE_WINDOW_SECONDS")
	bruteCleanupTimeout := mustHaveEnvDuration("BRUTE_FORCE_CLEANUP_TIMEOUT")

	bruteForceLimiterInterceptor, err := interceptors.NewUnaryBruteForceLimiterInterceptor(
		rdb, bruteForceLimit, bruteForceWindow, scriptPath, scriptLoadTimeout, bruteCleanupTimeout,
	)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create BruteForceLimiterInterceptor: %v", err)
	}

	// JWT-token check
	jwtSecret := mustHaveEnv("JWT_SECRET")
	accessTokenTTL := mustHaveEnvDuration("AUTH_ACCESS_TOKEN_TTL")

	tkMgr := tokens.NewTokenManager([]byte(jwtSecret), accessTokenTTL)
	tokenInterceptor, err := interceptors.NewUnaryTokenInterceptor(rdb, jwtSecret, tkMgr)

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

	// DB routine
	postgresConnStr := mustHaveEnv("POSTGRES_CONN_STR")
	postgresPool, err := pgxpool.New(ctx, postgresConnStr)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to connect to db: %v", err)
	}
	if err := postgresPool.Ping(ctx); err != nil {
		log.Fatalf("[SERVER]: DB ping error: %v", err)
	}
	defer postgresPool.Close()

	// handler
	// repository in service
	refreshTokenTTL := mustHaveEnvDuration("AUTH_REFRESH_TOKEN_TTL")
	bcryptCost := mustHaveEnvInt("AUTH_BCRYPT_COST")

	if bcryptCost < bcrypt.MinCost || bcryptCost > bcrypt.MaxCost {
		log.Fatal("[CONFIG]: Invalid AUTH_BCRYPT_COST")
	}

	authRepository := postgres.NewAuthRepository(postgresPool)
	authService := service.NewAuthService(authRepository, tkMgr, refreshTokenTTL, bcryptCost)
	authHandler := handler.NewAuthHandler(authService)

	auth.RegisterAuthServiceServer(grpcServer, authHandler)

	defaultPageSize := mustHaveEnvInt("POST_DEFAULT_PAGE_SIZE")
	maxPageSize := mustHaveEnvInt("POST_MAX_PAGE_SIZE")

	if defaultPageSize > maxPageSize {
		log.Fatal("[CONFIG]: POST_DEFAULT_PAGE_SIZE must not exceed POST_MAX_PAGE_SIZE")
	}

	postRepository := postgres.NewPostRepository(postgresPool)
	postService := service.NewPostService(postRepository, int32(defaultPageSize), int32(maxPageSize))
	postHandler := handler.NewPostHandler(postService)

	posts.RegisterPostServiceServer(grpcServer, postHandler)

	grpcAddr := mustHaveEnv("GRPC_ADDR")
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

	httpAddr := mustHaveEnv("HTTP_ADDR")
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

func mustHaveEnv(name string) string {
	value := os.Getenv(name)

	if strings.TrimSpace(value) == "" {
		log.Fatalf("[CONFIG]: %s is required", name)
	}

	return value
}

func mustHaveEnvInt(name string) int {
	value, err := strconv.ParseInt(mustHaveEnv(name), 10, 32)

	if err != nil || value <= 0 {
		log.Fatalf("[CONFIG]: %s must be a positive integer", name)
	}

	return int(value)
}

func mustHaveEnvDuration(name string) time.Duration {
	value, err := time.ParseDuration(mustHaveEnv(name))

	if err != nil || value <= 0 {
		log.Fatalf("[CONFIG]: %s must be a positive duration", name)
	}

	return value
}
