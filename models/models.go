package models

import (
	"time"

	"gorm.io/gorm"
)

// User はユーザー情報を表すモデルです
type User struct {
	ID        uint           `gorm:"primarykey" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-"`
	Name      string         `gorm:"size:100;not null" json:"name"`
	Email     string         `gorm:"size:100;not null" json:"email"`
	Age       int            `gorm:"default:0" json:"age"`
}

// Product は商品情報を表すモデルです
type Product struct {
	ID        uint           `gorm:"primarykey" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-"`
	Name      string         `gorm:"size:200;not null" json:"name"`
	Price     float64        `gorm:"not null" json:"price"`
	Stock     int            `gorm:"default:0" json:"stock"`
}

// Order は注文情報を表すモデルです
type Order struct {
	ID          uint           `gorm:"primarykey" json:"id"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-"`
	UserID      uint           `gorm:"not null" json:"user_id"`
	User        User           `gorm:"foreignKey:UserID" json:"user"`
	OrderDate   time.Time      `gorm:"not null" json:"order_date"`
	TotalAmount float64        `gorm:"not null" json:"total_amount"`
	Status      string         `gorm:"size:50;not null" json:"status"`
	OrderItems  []OrderItem    `gorm:"foreignKey:OrderID" json:"order_items"`
}

// OrderItem は注文明細を表すモデルです
type OrderItem struct {
	ID        uint           `gorm:"primarykey" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-"`
	OrderID   uint           `gorm:"not null" json:"order_id"`
	Order     Order          `gorm:"foreignKey:OrderID" json:"order"`
	ProductID uint           `gorm:"not null" json:"product_id"`
	Product   Product        `gorm:"foreignKey:ProductID" json:"product"`
	Quantity  int            `gorm:"not null" json:"quantity"`
	UnitPrice float64        `gorm:"not null" json:"unit_price"`
}

// CustomerEvent は顧客のイベントログを表すモデルです
type CustomerEvent struct {
	ID             uint           `gorm:"primarykey" json:"id"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `json:"-"`
	UserID         uint           `gorm:"not null" json:"user_id"`
	User           User           `gorm:"foreignKey:UserID" json:"user"`
	EventType      string         `gorm:"size:100;not null" json:"event_type"`
	EventData      string         `gorm:"type:text" json:"event_data"`
	EventTimestamp time.Time      `gorm:"not null" json:"event_timestamp"`
}

// Review は商品レビューを表すモデルです
type Review struct {
	ID         uint           `gorm:"primarykey" json:"id"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	DeletedAt  gorm.DeletedAt `json:"-"`
	UserID     uint           `gorm:"not null" json:"user_id"`
	User       User           `gorm:"foreignKey:UserID" json:"user"`
	ProductID  uint           `gorm:"not null" json:"product_id"`
	Product    Product        `gorm:"foreignKey:ProductID" json:"product"`
	Rating     int            `gorm:"not null" json:"rating"`
	Comment    string         `gorm:"type:text" json:"comment"`
	ReviewDate time.Time      `gorm:"not null" json:"review_date"`
}
