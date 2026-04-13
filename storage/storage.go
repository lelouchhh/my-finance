package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"finance/models"
)

type Storage interface {
	AddExpense(date time.Time, expense models.Expense) error
	GetByDate(date time.Time) ([]models.Expense, error)
	GetRange(from, to time.Time) ([]models.Expense, error)
}

type JSONStorage struct {
	dir string
}

func NewJSONStorage(dir string) *JSONStorage {
	return &JSONStorage{dir: dir}
}

func (s *JSONStorage) filePath(date time.Time) string {
	return filepath.Join(s.dir, date.Format("2006-01-02")+".json")
}

func (s *JSONStorage) load(date time.Time) (models.DayData, error) {
	path := s.filePath(date)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return models.DayData{Date: date.Format("2006-01-02")}, nil
		}
		return models.DayData{}, err
	}
	var day models.DayData
	if err := json.Unmarshal(data, &day); err != nil {
		return models.DayData{}, err
	}
	return day, nil
}

func (s *JSONStorage) save(day models.DayData) error {
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return err
	}
	date, err := time.Parse("2006-01-02", day.Date)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(day, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.filePath(date), data, 0644)
}

func (s *JSONStorage) AddExpense(date time.Time, expense models.Expense) error {
	day, err := s.load(date)
	if err != nil {
		return err
	}
	day.Expenses = append(day.Expenses, expense)
	return s.save(day)
}

func (s *JSONStorage) GetByDate(date time.Time) ([]models.Expense, error) {
	day, err := s.load(date)
	if err != nil {
		return nil, err
	}
	return day.Expenses, nil
}

func (s *JSONStorage) GetRange(from, to time.Time) ([]models.Expense, error) {
	var result []models.Expense
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		expenses, err := s.GetByDate(d)
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", d.Format("2006-01-02"), err)
		}
		result = append(result, expenses...)
	}
	return result, nil
}
