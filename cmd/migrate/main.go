package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"os"
	"time"

	"otel-sql-sample-app/models"

	"github.com/joho/godotenv"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func loadEnvFile() {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Not found .env file: %v", err)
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

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	return db, nil
}

// RunMigration はデータベースのマイグレーションを実行します
func RunMigration(db *gorm.DB) error {
	// 既存のテーブルを全てドロップ（逆順で削除して外部キー制約エラーを回避）
	log.Println("Dropping existing tables...")
	err := db.Migrator().DropTable(
		&models.Review{},
		&models.CustomerEvent{},
		&models.OrderItem{},
		&models.Order{},
		&models.Product{},
		&models.User{},
	)
	if err != nil {
		log.Printf("Warning: Failed to drop some tables: %v", err)
	}

	// テーブルの自動マイグレーション（新規作成）
	log.Println("Creating tables...")
	err = db.AutoMigrate(
		&models.User{},
		&models.Product{},
		&models.Order{},
		&models.OrderItem{},
		&models.CustomerEvent{},
		&models.Review{},
	)
	if err != nil {
		return err
	}

	log.Println("Database migration completed successfully")
	return nil
}

// loadJSONFile はJSONファイルを読み込んでデコードします
func loadJSONFile(filename string, v interface{}) error {
	data, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("failed to read file %s: %w", filename, err)
	}

	err = json.Unmarshal(data, v)
	if err != nil {
		return fmt.Errorf("failed to unmarshal JSON from %s: %w", filename, err)
	}

	return nil
}

// SeedData はサンプルデータをデータベースに投入します
func SeedData(db *gorm.DB) error {
	// ユーザーデータのシード
	var users []models.User
	if err := loadJSONFile("./data/seed_users.json", &users); err != nil {
		return err
	}

	for _, user := range users {
		if err := db.Create(&user).Error; err != nil {
			return err
		}
		log.Printf("Created user: %s", user.Email)
	}

	// 商品データのシード
	var products []models.Product
	if err := loadJSONFile("./data/seed_products.json", &products); err != nil {
		return err
	}

	for _, product := range products {
		if err := db.Create(&product).Error; err != nil {
			return err
		}
		log.Printf("Created product: %s", product.Name)
	}

	log.Println("Database seeding completed successfully")
	return nil
}

// SeedPerformanceData は性能検証用の大量データをデータベースに投入します
func SeedPerformanceData(db *gorm.DB) error {
	rand.Seed(time.Now().UnixNano())

	log.Println("Starting performance data seeding...")

	// 1. 大量のユーザーを生成（50,000件）
	log.Println("Seeding users...")
	users := make([]models.User, 50000)
	for i := 0; i < 50000; i++ {
		users[i] = models.User{
			Name:  fmt.Sprintf("User %d", i+1),
			Email: fmt.Sprintf("user%d@example.com", i+1),
			Age:   rand.Intn(60) + 18,
		}
	}
	if err := db.CreateInBatches(users, 1000).Error; err != nil {
		return fmt.Errorf("failed to seed users: %w", err)
	}
	log.Println("Users seeded successfully")

	// 2. 大量の商品を生成（5,000件）
	log.Println("Seeding products...")
	products := make([]models.Product, 5000)
	categories := []string{"Electronics", "Books", "Clothing", "Food", "Toys", "Sports", "Home", "Beauty"}
	for i := 0; i < 5000; i++ {
		category := categories[rand.Intn(len(categories))]
		products[i] = models.Product{
			Name:  fmt.Sprintf("%s Product %d", category, i+1),
			Price: float64(rand.Intn(10000)+100) / 100.0,
			Stock: rand.Intn(1000),
		}
	}
	if err := db.CreateInBatches(products, 1000).Error; err != nil {
		return fmt.Errorf("failed to seed products: %w", err)
	}
	log.Println("Products seeded successfully")

	// 3. 大量の注文を生成（200,000件）
	log.Println("Seeding orders...")
	orders := make([]models.Order, 200000)
	statuses := []string{"pending", "processing", "shipped", "delivered", "cancelled"}
	baseTime := time.Now().AddDate(-1, 0, 0) // 1年前から
	for i := 0; i < 200000; i++ {
		orderDate := baseTime.Add(time.Duration(rand.Intn(365*24)) * time.Hour)
		orders[i] = models.Order{
			UserID:      uint(rand.Intn(50000) + 1),
			OrderDate:   orderDate,
			TotalAmount: float64(rand.Intn(50000)+1000) / 100.0,
			Status:      statuses[rand.Intn(len(statuses))],
		}
	}
	if err := db.CreateInBatches(orders, 1000).Error; err != nil {
		return fmt.Errorf("failed to seed orders: %w", err)
	}
	log.Println("Orders seeded successfully")

	// 4. 大量の注文明細を生成（600,000件、各注文に平均3アイテム）
	log.Println("Seeding order items...")
	orderItems := make([]models.OrderItem, 600000)
	itemIndex := 0
	for orderID := 1; orderID <= 200000; orderID++ {
		numItems := rand.Intn(4) + 1 // 1-4アイテム
		for j := 0; j < numItems && itemIndex < 600000; j++ {
			productID := uint(rand.Intn(5000) + 1)
			quantity := rand.Intn(5) + 1
			unitPrice := float64(rand.Intn(10000)+100) / 100.0
			orderItems[itemIndex] = models.OrderItem{
				OrderID:   uint(orderID),
				ProductID: productID,
				Quantity:  quantity,
				UnitPrice: unitPrice,
			}
			itemIndex++
		}
	}
	orderItems = orderItems[:itemIndex]
	if err := db.CreateInBatches(orderItems, 1000).Error; err != nil {
		return fmt.Errorf("failed to seed order items: %w", err)
	}
	log.Println("Order items seeded successfully")

	// 5. 大量の顧客イベントを生成（500,000件）
	log.Println("Seeding customer events...")
	customerEvents := make([]models.CustomerEvent, 500000)
	eventTypes := []string{"page_view", "product_view", "add_to_cart", "remove_from_cart", "checkout", "login", "logout", "search"}
	for i := 0; i < 500000; i++ {
		eventTimestamp := baseTime.Add(time.Duration(rand.Intn(365*24*60)) * time.Minute)
		eventType := eventTypes[rand.Intn(len(eventTypes))]
		eventData := fmt.Sprintf(`{"product_id": %d, "session_id": "%s"}`, rand.Intn(5000)+1, fmt.Sprintf("session_%d", rand.Intn(50000)))
		customerEvents[i] = models.CustomerEvent{
			UserID:         uint(rand.Intn(50000) + 1),
			EventType:      eventType,
			EventData:      eventData,
			EventTimestamp: eventTimestamp,
		}
	}
	if err := db.CreateInBatches(customerEvents, 1000).Error; err != nil {
		return fmt.Errorf("failed to seed customer events: %w", err)
	}
	log.Println("Customer events seeded successfully")

	// 6. 大量のレビューを生成（150,000件）
	log.Println("Seeding reviews...")
	reviews := make([]models.Review, 150000)
	comments := []string{
		"Great product!",
		"Not bad, but could be better.",
		"Excellent quality!",
		"Disappointing purchase.",
		"Good value for money.",
		"Would recommend to others.",
		"Not worth the price.",
		"Amazing! Exceeded expectations.",
	}
	for i := 0; i < 150000; i++ {
		reviewDate := baseTime.Add(time.Duration(rand.Intn(365*24)) * time.Hour)
		reviews[i] = models.Review{
			UserID:     uint(rand.Intn(50000) + 1),
			ProductID:  uint(rand.Intn(5000) + 1),
			Rating:     rand.Intn(5) + 1,
			Comment:    comments[rand.Intn(len(comments))],
			ReviewDate: reviewDate,
		}
	}
	if err := db.CreateInBatches(reviews, 1000).Error; err != nil {
		return fmt.Errorf("failed to seed reviews: %w", err)
	}
	log.Println("Reviews seeded successfully")

	log.Println("Performance data seeding completed successfully")
	return nil
}

func main() {
	loadEnvFile()

	log.SetFlags(0)
	log.Println("Starting database migration...")

	// データベース接続の初期化
	db, err := initDB()
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	// マイグレーションの実行
	if err := RunMigration(db); err != nil {
		log.Fatalf("Failed to run migration: %v", err)
	}

	// データシードの実行
	if err := SeedData(db); err != nil {
		log.Fatalf("Failed to seed data: %v", err)
	}

	// 性能検証用の大量データシード
	if err := SeedPerformanceData(db); err != nil {
		log.Fatalf("Failed to seed performance data: %v", err)
	}

	log.Println("Migration completed successfully!")
}
