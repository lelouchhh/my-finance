package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"finance/models"
)

type Storage interface {
	AddExpense(chatID int64, date time.Time, expense models.Expense) error
	GetByDate(chatID int64, date time.Time) ([]models.Expense, error)
	GetRange(chatID int64, from, to time.Time) ([]models.Expense, error)
	RemoveLast(chatID int64, date time.Time) (*models.Expense, error)
	RegisterChat(chatID int64) error
	AllChatIDs() ([]int64, error)
}

type JSONStorage struct {
	dir string
	mu  sync.Mutex
}

func NewJSONStorage(dir string) *JSONStorage {
	return &JSONStorage{dir: dir}
}

func (s *JSONStorage) chatDir(chatID int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(chatID, 10))
}

func (s *JSONStorage) filePath(chatID int64, date time.Time) string {
	return filepath.Join(s.chatDir(chatID), date.Format("2006-01-02")+".json")
}

func (s *JSONStorage) load(chatID int64, date time.Time) (models.DayData, error) {
	data, err := os.ReadFile(s.filePath(chatID, date))
	if err != nil {
		if os.IsNotExist(err) {
			return models.DayData{Date: date.Format("2006-01-02")}, nil
		}
		return models.DayData{}, err
	}
	var day models.DayData
	return day, json.Unmarshal(data, &day)
}

func (s *JSONStorage) save(chatID int64, day models.DayData) error {
	if err := os.MkdirAll(s.chatDir(chatID), 0755); err != nil {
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
	return os.WriteFile(s.filePath(chatID, date), data, 0644)
}

func (s *JSONStorage) AddExpense(chatID int64, date time.Time, expense models.Expense) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	day, err := s.load(chatID, date)
	if err != nil {
		return err
	}
	day.Expenses = append(day.Expenses, expense)
	return s.save(chatID, day)
}

func (s *JSONStorage) GetByDate(chatID int64, date time.Time) ([]models.Expense, error) {
	return func() ([]models.Expense, error) {
		day, err := s.load(chatID, date)
		if err != nil {
			return nil, err
		}
		return day.Expenses, nil
	}()
}

func (s *JSONStorage) GetRange(chatID int64, from, to time.Time) ([]models.Expense, error) {
	var result []models.Expense
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		expenses, err := s.GetByDate(chatID, d)
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", d.Format("2006-01-02"), err)
		}
		result = append(result, expenses...)
	}
	return result, nil
}

func (s *JSONStorage) RemoveLast(chatID int64, date time.Time) (*models.Expense, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	day, err := s.load(chatID, date)
	if err != nil {
		return nil, err
	}
	if len(day.Expenses) == 0 {
		return nil, nil
	}
	last := day.Expenses[len(day.Expenses)-1]
	day.Expenses = day.Expenses[:len(day.Expenses)-1]
	return &last, s.save(chatID, day)
}

// --- Subscribers ---

func (s *JSONStorage) subscribersPath() string {
	return filepath.Join(s.dir, "subscribers.json")
}

func (s *JSONStorage) RegisterChat(chatID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, _ := s.readSubscribers()
	for _, id := range ids {
		if id == chatID {
			return nil
		}
	}
	return s.writeSubscribers(append(ids, chatID))
}

func (s *JSONStorage) AllChatIDs() ([]int64, error) {
	return s.readSubscribers()
}

func (s *JSONStorage) readSubscribers() ([]int64, error) {
	data, err := os.ReadFile(s.subscribersPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ids []int64
	return ids, json.Unmarshal(data, &ids)
}

func (s *JSONStorage) writeSubscribers(ids []int64) error {
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return err
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return os.WriteFile(s.subscribersPath(), data, 0644)
}
