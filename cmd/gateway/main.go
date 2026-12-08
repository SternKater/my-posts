package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"my-post/internal/delivery/grpc/handler"
	"my-post/internal/delivery/grpc/interceptors"
	"my-post/internal/repository/mock"
	"my-post/internal/repository/postgres"
	"my-post/internal/service"
	"my-post/internal/tokens"
	"my-post/pkg/auth"
	posts "my-post/pkg/post"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Reddis
	redisConnStr := os.Getenv("REDIS_CONN_STR")
	if redisConnStr == "" {
		redisConnStr = "localhost:6380"
	}
	rdb := redis.NewClient(&redis.Options{Addr: redisConnStr})
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("[SERVER]: Failed to ping Redis: %v", err)
	}
	defer rdb.Close()
	// Rate Limit check
	rateLimiterInterceptor, err := interceptors.NewUnaryRateLimiterInterceptor(rdb, 10, 60, "scripts/lua/rate_limiter.lua")
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create RateLimiterInterceptor: %v", err)
	}
	// BruteForce Limit check
	bruteForceLimiterInterceptor, err := interceptors.NewUnaryBruteForceLimiterInterceptor(rdb, 5, 30, "scripts/lua/rate_limiter.lua")
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create BruteForceLimiterInterceptor: %v", err)
	}
	// JWT-token check
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal(tokens.ErrJWTSecretRequired)
		jwtSecret = "jwt-secret"
	}

	tkMgr := tokens.NewTokenManager([]byte(jwtSecret))
	tokenInterceptor, err := interceptors.NewUnaryTokenInterceptor(rdb, tkMgr)
	if err != nil {
		log.Fatalf("[SERVER]: Failed to create UnaryTokenInterceptor")
	}

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			rateLimiterInterceptor.UnaryServerInterceptor,
			bruteForceLimiterInterceptor.UnaryServerInterceptor,
			tokenInterceptor.UnaryServerInterceptor,
		),
	)

	// DB routine
	postgresConnStr := os.Getenv("POSTGRES_CONN_STR")
	if postgresConnStr == "" {
		postgresConnStr = "postgres://user:password@localhost:5433/my-post-db"
	}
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
	authRepository := postgres.NewAuthRepository(postgresPool)
	authService := service.NewAuthService(authRepository, tkMgr)
	authHandler := handler.NewAuthHandler(authService)

	auth.RegisterAuthServiceServer(grpcServer, authHandler)

	postRepository := mock.NewMockPostRepository()
	postService := service.NewPostService(postRepository)
	postHandler := handler.NewPostHandler(postService)

	posts.RegisterPostServiceServer(grpcServer, postHandler)

	lis, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatalf("Failed to listen: %v", err)
	}

	go func() {
		log.Println("🚀[SERVER]: gRPC server is started on :50051")
		if err := grpcServer.Serve(lis); err != nil && err != grpc.ErrServerStopped {
			log.Fatalf("[SERVER]: Failed to serve: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("🛑[SERVER]: Shutdown signal received. Stopping gracefully...")

	grpcServer.GracefulStop()

	log.Println("👋[SERVER]: Server successfully stopped. Bye!")
}
