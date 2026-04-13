Ты — senior Go backend engineer. Реализуй Telegram-бота для личного учета финансов с фиксированными требованиями ниже. Не предлагай альтернативы, не рассуждай — просто следуй спецификации.

# 1. ТЕХНОЛОГИИ
- Telegram Bot API (любая стабильная библиотека)
- Хранение: JSON-файлы
- Без БД

# 2. СТРУКТУРА ПРОЕКТА

Сделай структуру:
- Чистая архитектура

# 3. ХРАНЕНИЕ ДАННЫХ (ОБЯЗАТЕЛЬНО JSON)

Формат: файл на каждый день

data/YYYY-MM-DD.json

Структура файла:

{
  "date": "2026-04-13",
  "expenses": [
    {
      "category": "food",
      "amount": 1800,
      "comment": "lunch",
      "timestamp": "2026-04-13T14:20:00"
    }
  ]
}

# 4. КОНФИГ (ОСНОВА ВСЕГО)

Сделай полный конфиг config.yaml:

monthly_income: 290000

fixed:
  rent: 60000

limits:
  daily_total: 4500
  weekly_total: 35000

  food_daily: 2000
  taxi_monthly: 15000
  clothes_monthly: 40000
  nicotine_monthly: 7000
  subscriptions_monthly: 7000
  medicine_monthly: 3000

allocations:
  uncontrolled_percent: 10

big_purchases:
  clothes_extra:
    amount: 50000
    period_months: 3

  tech:
    amount: 180000
    period_months: 6

baseline:
  food_daily: 2000

categories:
  - food
  - taxi
  - clothes
  - nicotine
  - subscriptions
  - medicine
  - bars
  - transport
  - entertainment
  - home
  - unexpected
  - big_purchase
  - dental
  - misc

timezone: "Europe/Moscow"

# 5. ФУНКЦИОНАЛ (РЕАЛИЗОВАТЬ ВСЁ)

Реализуй строго:

1. Добавление расхода
2. Получение расходов за:
   - день
   - неделю
   - месяц
   - Период, формат: dd-mm-yyyy, dd-mm-yyyy
   - период, по date: 3d, 3m, 3y. 3 - example, 
3. Подсчет:
   - total spent today
   - total spent week
   - total spent month
4. Подсчет overpay:
   - сравнивать с baseline и limits
5. Подсчет saved:
   - если ниже baseline
6. Подсчет category usage:
   - сколько потрачено по категории
7. Подсчет daily average
8. Подсчет burn rate:
   monthly_spent / дни
9. Подсчет runway:
   income / burn_rate

10. Амортизация крупных покупок:
   amount / period_months → monthly pressure

11. Неконтролируемые расходы:
   monthly_income * percent

12. Weekly budget:
   limits.weekly_total

# 6. TELEGRAM КОМАНДЫ (СТРОГО)

Реализуй команды:

/add <category> <amount> [comment]

/today  
→ список трат за день + total

/week  
→ total + среднее

/month  
→ total + breakdown

/overpay  
→ сколько превышено сегодня и за месяц

/saved  
→ сколько сэкономлено

/limits  
→ показать все лимиты

/stats  
→ полный отчет:
  - total month
  - burn rate
  - runway
  - biggest categories
  - monthly pressure

/goal <amount> <days>  
→ сколько нужно экономить в день

# 7. ЛОГИКА OVERPAY

Для еды:
если за день > food_daily:
  overpay = difference

Для дня:
если > daily_total:
  overpay

# 8. ЛОГИКА SAVED

если:
spent < baseline

saved = baseline - spent

# 9. ДОП ФИЧИ (ОБЯЗАТЕЛЬНО)

Реализуй:

1. Fragmentation detection:
   если >2 food расходов за день → отметить

2. Category pressure:
   топ 3 категории по расходам за месяц

3. Controlled day:
   если не превышен daily_total → true

4. Recovery:
   если overpay сегодня:
     показать сколько дней по baseline нужно, чтобы компенсировать

5. Comfort tax:
   taxi + delivery food (food > baseline)
   показать сумму

# 10. STORAGE API

Сделай интерфейс:

type Storage interface {
  AddExpense(...)
  GetByDate(...)
  GetRange(...)
}

# 11. СЕРВИСНЫЙ СЛОЙ

FinanceService:
- AddExpense
- GetToday
- GetWeek
- GetMonth
- CalcOverpay
- CalcSaved
- CalcStats

# 12. ВЫВОД БОТА (ВАЖНО)

Формат лаконичный:

Today:
Food: 1800
Taxi: 1500
Total: 3300

Overpay: +800
Saved: 0

Не использовать эмодзи и лишний текст.

# 13. КОД

Выведи:

1. main.go
2. config loader
3. models
4. storage (JSON)
5. service
6. telegram handler
7. пример config.yaml
8. пример data файла

Код должен быть рабочим, без псевдокода.

# 14. ЗАПРЕТЫ

- не предлагать альтернативы
- не использовать базы данных
- не делать сложную архитектуру
- не использовать float

Сделай простой, чистый и расширяемый код.

# 15. Предложить новые решения в виде краткого мд файла в формате
- Идея: причина: сложность [n/10]