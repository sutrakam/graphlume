package models

import "gorm.io/gorm"

type User struct {
	gorm.Model
	Name string `gorm:"column:name"`
}

type Order struct {
	gorm.Model
}

func Users(db *gorm.DB) (out []User) {
	db.Find(&out)
	db.Create(&User{})
	return
}
