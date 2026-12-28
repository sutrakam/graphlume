package store

import (
	"example.com/app/models"
	"gorm.io/gorm"

	vendored "other.example/pkg/models"
)

type S struct{ db *gorm.DB }

// Company here is a different type with no table of its own.
type Company struct{ X int }

func (s *S) List() ([]models.Company, error) {
	var cs []models.Company
	err := s.db.Where("x = ?", 1).Find(&cs).Error
	return cs, err
}

func (s *S) Add(c *models.Company) error { return s.db.Create(c).Error }

func (s *S) Local() { s.db.Create(&Company{}) }

func (s *S) Orders() { s.db.Delete(&models.Order{}) }

func (s *S) Vendor() { s.db.Create(&vendored.Company{}) }
