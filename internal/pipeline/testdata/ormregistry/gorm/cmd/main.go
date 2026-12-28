package main

import (
	"example.com/app/models"
	"gorm.io/gorm"
)

func migrate(db *gorm.DB) {
	db.AutoMigrate(&models.Company{}, &models.User{}, &models.Order{})
}

func main() { migrate(nil) }
