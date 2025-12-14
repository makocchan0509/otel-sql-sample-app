package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	otellog "otel-sql-sample-app/log"
	"runtime"
	"time"

	"otel-sql-sample-app/models"

	"cloud.google.com/go/profiler"
	sqlcommentercore "github.com/google/sqlcommenter/go/core"
	gosql "github.com/google/sqlcommenter/go/database/sql"
	"github.com/joho/godotenv"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	"google.golang.org/grpc"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/plugin/opentelemetry/tracing"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.7.0"
)

var tracer = otel.GetTracerProvider().Tracer("main")

type Entry struct {
	Message        string         `json:"message"`
	Severity       string         `json:"severity,omitempty"`
	Trace          string         `json:"logging.googleapis.com/trace,omitempty"`
	SpanId         string         `json:"logging.googleapis.com/spanId,omitempty"`
	ServiceName    string         `json:"service_name,omitempty"`
	Repository     string         `json:"repository,omitempty"`
	SourceLocation SourceLocation `json:"logging.googleapis.com/sourceLocation,omitempty"`
	TraceSampled   bool           `json:"logging.googleapis.com/trace_sampled,omitempty"`
}

type SourceLocation struct {
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Function string `json:"function,omitempty"`
}

// writeLog はエントリ構造体をCloud Loggingが期待するJSON形式で書き出します。
func writeLog(e Entry) {
	if e.Severity == "" {
		e.Severity = "INFO"
	}
	e.ServiceName = os.Getenv("APP_NAME")
	e.Repository = os.Getenv("REPOSITORY")
	pc, file, line, ok := runtime.Caller(1)
	if ok {
		fn := runtime.FuncForPC(pc)
		e.SourceLocation = SourceLocation{
			File:     file,
			Line:     line,
			Function: fn.Name(),
		}
	}
	out, err := json.Marshal(e)
	if err != nil {
		log.Printf("json.Marshal: %v", err)
	}
	log.Println(string(out))
}

func loadEnvFile() {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Not found .env file: %v", err)
	}
}

func makeTraceIdFmt(traceId string) string {
	return fmt.Sprintf("projects/%s/traces/%s", os.Getenv("PROJECT_ID"), traceId)
}

func initTraceProvider(ctx context.Context, otelAgentAddr string, serviceName string) func() {

	res, err := resource.New(ctx,
		resource.WithFromEnv(),
		resource.WithProcess(),
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithAttributes(
			// the service name used to display traces in backends
			semconv.ServiceNameKey.String(serviceName),
		),
	)
	if err != nil {
		return nil
	}

	traceClient := otlptracegrpc.NewClient(
		otlptracegrpc.WithInsecure(),
		otlptracegrpc.WithEndpoint(otelAgentAddr),
		otlptracegrpc.WithDialOption(grpc.WithBlock()))
	exporter, err := otlptrace.New(ctx, traceClient)
	if err != nil {
		return nil
	}

	bsp := sdktrace.NewBatchSpanProcessor(exporter)
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(bsp),
	)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	otel.SetTracerProvider(tracerProvider)

	return func() {
		cxt, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if err := exporter.Shutdown(cxt); err != nil {
			otel.Handle(err)
		}
	}
}

// initDB はMySQLデータベースへの接続を初期化します
func initDB() (*gorm.DB, error) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		os.Getenv("DB_USER"),
		os.Getenv("DB_PASSWORD"),
		os.Getenv("DB_HOST"),
		os.Getenv("DB_PORT"),
		os.Getenv("DB_NAME"),
	)

	dbConnPool, err := gosql.Open("mysql", dsn, sqlcommentercore.CommenterOptions{
		Config: sqlcommentercore.CommenterConfig{
			EnableDBDriver:    true,
			EnableRoute:       true,
			EnableFramework:   true,
			EnableAction:      true,
			EnableTraceparent: true,
			EnableApplication: true,
		},
		Tags: sqlcommentercore.StaticTags{
			Application: os.Getenv("APP_NAME"),
		},
	})
	if err != nil {
		panic(err)
	}

	// カスタムTraceHandlerを使用してslogロガーを設定
	baseHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	})
	traceHandler := otellog.NewTraceHandler(baseHandler, &otellog.TraceHandlerConfig{
		TraceIDKey:      "logging.googleapis.com/trace",
		SpanIDKey:       "logging.googleapis.com/spanId",
		TraceSampledKey: "logging.googleapis.com/trace_sampled",
	})
	slogger := slog.New(traceHandler)

	// 2. 作成したカスタムGORMロガーをインスタンス化
	customGormLogger := otellog.NewSlogGormLogger(slogger, slog.LevelDebug, 200*time.Millisecond)

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn: dbConnPool,
	}), &gorm.Config{Logger: customGormLogger})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	// OpenTelemetryプラグインを登録してトレース情報をSQLコメントに埋め込む
	if err := db.Use(tracing.NewPlugin()); err != nil {
		return nil, fmt.Errorf("failed to use tracing plugin: %w", err)
	}

	return db, nil
}

type handler struct {
	cli http.Client
	db  *gorm.DB
}

func newHandler(db *gorm.DB) *handler {
	hc := http.Client{
		Transport: otelhttp.NewTransport(http.DefaultTransport),
	}
	return &handler{
		cli: hc,
		db:  db,
	}
}

func (h *handler) sleep(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "sleep")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Handling request",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	// // 30%の確率でエラーを発生させる
	// if rand.Float64() < 0.3 {
	// 	writeLog(Entry{
	// 		Severity:     "ERROR",
	// 		Message:      "Simulated error occurred in sleep endpoint",
	// 		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
	// 		SpanId:       span.SpanContext().SpanID().String(),
	// 		TraceSampled: true,
	// 	})
	// 	w.Header().Set("Content-Type", "application/json")
	// 	w.WriteHeader(http.StatusInternalServerError)
	// 	w.Write([]byte(`{"error": "Internal server error"}`))
	// 	return
	// }

	n := rand.Intn(6)
	time.Sleep(time.Duration(n) * time.Second)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"message": "Hello, World!"}`))
}

func (h *handler) sleepAndServiceCall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	child, span := tracer.Start(ctx, "sleepAndServiceCall")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Handle request. This function will call other service",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	// // 30%の確率でエラーを発生させる
	// if rand.Float64() < 0.3 {
	// 	writeLog(Entry{
	// 		Severity:     "ERROR",
	// 		Message:      "Simulated error occurred in sleepAndServiceCall endpoint",
	// 		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
	// 		SpanId:       span.SpanContext().SpanID().String(),
	// 		TraceSampled: true,
	// 	})
	// 	w.Header().Set("Content-Type", "application/json")
	// 	w.WriteHeader(http.StatusInternalServerError)
	// 	w.Write([]byte(`{"error": "Internal server error"}`))
	// 	return
	// }

	n := rand.Intn(6)
	time.Sleep(time.Duration(n) * time.Second)

	hreq, err := http.NewRequestWithContext(child, "GET", os.Getenv("ENDPOINT"), nil)
	if err != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed create http request: %v", err),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp, err := h.cli.Do(hreq)
	if err != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed call request: %v", err),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	resp.Body.Close()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"message": "Hello, World!"}`))

}

func (h *handler) inefficient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "inefficient")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Handling inefficient request",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	// // 30%の確率でエラーを発生させる
	// if rand.Float64() < 0.3 {
	// 	writeLog(Entry{
	// 		Severity:     "ERROR",
	// 		Message:      "Simulated error occurred in inefficient endpoint",
	// 		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
	// 		SpanId:       span.SpanContext().SpanID().String(),
	// 		TraceSampled: true,
	// 	})
	// 	w.Header().Set("Content-Type", "application/json")
	// 	w.WriteHeader(http.StatusInternalServerError)
	// 	w.Write([]byte(`{"error": "Internal server error"}`))
	// 	return
	// }

	// Calculate a reasonably high Fibonacci number to consume CPU
	result := fibonacci(40)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(fmt.Sprintf(`{"message": "Calculated fibonacci.", "result": %d}`, result)))
}

func fibonacci(n int) int {
	if n <= 1 {
		return n
	}
	return fibonacci(n-1) + fibonacci(n-2)
}

func (h *handler) getUsers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getUsers")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Fetching users from database",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	var users []models.User
	result := h.db.WithContext(ctx).Find(&users)
	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to fetch users: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to fetch users"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"users": users,
		"count": len(users),
	})
}

func (h *handler) getProducts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getProducts")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Fetching products from database",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	var products []models.Product
	result := h.db.WithContext(ctx).Find(&products)
	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to fetch products: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to fetch products"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"products": products,
		"count":    len(products),
	})
}

func (h *handler) getHeavyOrders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getHeavyOrders")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Fetching orders with joins (heavy query)",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	var orders []models.Order
	// インデックスがないためJOINが遅い
	result := h.db.WithContext(ctx).
		Preload("User").
		Preload("OrderItems").
		Preload("OrderItems.Product").
		Limit(100).
		Find(&orders)

	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to fetch orders: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to fetch orders"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"orders": orders,
		"count":  len(orders),
	})
}

func (h *handler) getUserOrderAnalytics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getUserOrderAnalytics")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Computing user order analytics (heavy aggregation)",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	type UserStats struct {
		UserID       uint    `json:"user_id"`
		UserName     string  `json:"user_name"`
		UserEmail    string  `json:"user_email"`
		OrderCount   int64   `json:"order_count"`
		TotalSpent   float64 `json:"total_spent"`
		AverageOrder float64 `json:"average_order"`
	}

	var stats []UserStats
	result := h.db.WithContext(ctx).
		Model(&models.Order{}).
		Select("users.id as user_id, users.name as user_name, users.email as user_email, COUNT(orders.id) as order_count, SUM(orders.total_amount) as total_spent, AVG(orders.total_amount) as average_order").
		Joins("JOIN users ON users.id = orders.user_id").
		Group("users.id, users.name, users.email").
		Order("total_spent DESC").
		Limit(50).
		Scan(&stats)

	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to compute analytics: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to compute analytics"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"user_stats": stats,
		"count":      len(stats),
	})
}

func (h *handler) getProductStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getProductStats")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Computing product review statistics (heavy aggregation)",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	type ProductStats struct {
		ProductID     uint    `json:"product_id"`
		ProductName   string  `json:"product_name"`
		ReviewCount   int64   `json:"review_count"`
		AverageRating float64 `json:"average_rating"`
		OrderCount    int64   `json:"order_count"`
	}

	var stats []ProductStats
	// インデックスがないため複数JOINとGROUP BYが非常に遅い
	result := h.db.WithContext(ctx).
		Model(&models.Product{}).
		Select("products.id as product_id, products.name as product_name, COUNT(DISTINCT reviews.id) as review_count, AVG(reviews.rating) as average_rating, COUNT(DISTINCT order_items.id) as order_count").
		Joins("LEFT JOIN reviews ON reviews.product_id = products.id").
		Joins("LEFT JOIN order_items ON order_items.product_id = products.id").
		Group("products.id, products.name").
		Order("review_count DESC").
		Limit(50).
		Scan(&stats)

	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to compute product stats: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to compute product stats"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"product_stats": stats,
		"count":         len(stats),
	})
}

func (h *handler) getCustomerActivity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getCustomerActivity")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Fetching customer activity logs (heavy query)",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	var events []models.CustomerEvent
	// インデックスがないためJOINとソートが遅い
	result := h.db.WithContext(ctx).
		Preload("User").
		Order("event_timestamp DESC").
		Limit(1000).
		Find(&events)

	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to fetch customer activity: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to fetch customer activity"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"events": events,
		"count":  len(events),
	})
}

// getRecentReviews は最近のレビューを取得します（複数JOINで重い）
func (h *handler) getRecentReviews(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, span := tracer.Start(ctx, "getRecentReviews")
	defer span.End()

	writeLog(Entry{
		Severity:     "INFO",
		Message:      "Fetching recent reviews (heavy query with joins)",
		Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
		SpanId:       span.SpanContext().SpanID().String(),
		TraceSampled: true,
	})

	var reviews []models.Review
	// インデックスがないため複数JOINとソートが遅い
	result := h.db.WithContext(ctx).
		Preload("User").
		Preload("Product").
		Order("review_date DESC").
		Limit(500).
		Find(&reviews)

	if result.Error != nil {
		writeLog(Entry{
			Severity:     "ERROR",
			Message:      fmt.Sprintf("Failed to fetch reviews: %v", result.Error),
			Trace:        makeTraceIdFmt(span.SpanContext().TraceID().String()),
			SpanId:       span.SpanContext().SpanID().String(),
			TraceSampled: true,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error": "Failed to fetch reviews"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"reviews": reviews,
		"count":   len(reviews),
	})
}

func main() {
	loadEnvFile()

	ctx := context.Background()
	port := os.Getenv("APP_PORT")
	appName := os.Getenv("APP_NAME")
	oltpAddr := os.Getenv("OTEL_AGENT_ENDPOINT")

	log.SetFlags(0)

	// Cloud Profilerの初期化
	if err := profiler.Start(profiler.Config{
		Service:        appName,
		ServiceVersion: "1.0.0",
		ProjectID:      os.Getenv("PROJECT_ID"),
	}); err != nil {
		log.Fatalf("Failed to start profiler: %v", err)
	}

	shutdown := initTraceProvider(ctx, oltpAddr, appName)
	defer shutdown()

	// データベース接続の初期化
	db, err := initDB()
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	h := newHandler(db)
	mux := http.NewServeMux()
	mux.Handle("/api/v1/sleep", http.HandlerFunc(h.sleep))
	mux.Handle("/api/v1/chain", http.HandlerFunc(h.sleepAndServiceCall))
	mux.Handle("/api/v1/inefficient", http.HandlerFunc(h.inefficient))
	mux.Handle("/api/v1/users", http.HandlerFunc(h.getUsers))
	mux.Handle("/api/v1/products", http.HandlerFunc(h.getProducts))

	// 性能検証用の重いクエリエンドポイント
	mux.Handle("/api/v1/heavy-orders", http.HandlerFunc(h.getHeavyOrders))
	mux.Handle("/api/v1/analytics/users", http.HandlerFunc(h.getUserOrderAnalytics))
	mux.Handle("/api/v1/analytics/products", http.HandlerFunc(h.getProductStats))
	mux.Handle("/api/v1/customer-activity", http.HandlerFunc(h.getCustomerActivity))
	mux.Handle("/api/v1/reviews/recent", http.HandlerFunc(h.getRecentReviews))

	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status": "OK"}`))
	}))

	writeLog(Entry{
		Severity: "INFO",
		Message:  "Starting Http Server...",
	})
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%s", port), otelhttp.NewHandler(mux, "server",
		otelhttp.WithMessageEvents(otelhttp.ReadEvents, otelhttp.WriteEvents),
	)))
}
