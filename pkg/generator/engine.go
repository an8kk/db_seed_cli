package generator

import (
	"fmt"
	"math/rand"
	"strings"
	"time"

	"db-seed/pkg/db"
)

// UniqueFKState tracks the state of unique foreign key constraints to ensure 1-to-1 matching.
type UniqueFKState struct {
	values []any
	index  int
}

// Engine implements semantic and rule-based mock data generation.
type Engine struct {
	rand           *rand.Rand
	schema         *db.SchemaInfo
	uniqueRegistry map[string]map[any]bool    // "table.column" -> set of generated values
	fkRegistry     map[string][]any           // "table.column" -> list of generated values
	uniqueFKStates map[string]*UniqueFKState  // "table.column" -> state of unique foreign key choices
}

// NewEngine creates a new generation Engine.
func NewEngine(schema *db.SchemaInfo) *Engine {
	return &Engine{
		rand:           rand.New(rand.NewSource(time.Now().UnixNano())),
		schema:         schema,
		uniqueRegistry: make(map[string]map[any]bool),
		fkRegistry:     make(map[string][]any),
		uniqueFKStates: make(map[string]*UniqueFKState),
	}
}

// RegisterPKs records generated primary key values for reference by downstream foreign keys.
func (e *Engine) RegisterPKs(table string, column string, values []any) {
	key := fmt.Sprintf("%s.%s", table, column)
	e.fkRegistry[key] = append(e.fkRegistry[key], values...)
}

// GetParentPKs retrieves the generated primary keys for a table/column.
func (e *Engine) GetParentPKs(table string, column string) []any {
	key := fmt.Sprintf("%s.%s", table, column)
	return e.fkRegistry[key]
}

// FindFK looks up if a column is a foreign key.
func (e *Engine) FindFK(table string, columnName string) (db.ForeignKey, bool) {
	t, exists := e.schema.Tables[table]
	if !exists {
		return db.ForeignKey{}, false
	}
	for _, fk := range t.ForeignKeys {
		if fk.FromColumn == columnName {
			return fk, true
		}
	}
	return db.ForeignKey{}, false
}

// ResetUniqueFKStates resets 1-to-1 foreign key mapping states between tables.
func (e *Engine) ResetUniqueFKStates() {
	e.uniqueFKStates = make(map[string]*UniqueFKState)
}

// GenerateValue generates a realistic data value for a column in a table.
func (e *Engine) GenerateValue(table string, col db.Column, sequentialID int) (any, error) {
	// 1. Enforce Foreign Keys (FK)
	if fk, ok := e.FindFK(table, col.Name); ok {
		if col.IsUnique {
			return e.getUniqueFKValue(table, col.Name, fk.ToTable, fk.ToColumn)
		}
		parentVals := e.GetParentPKs(fk.ToTable, fk.ToColumn)
		if len(parentVals) == 0 {
			if col.IsNullable {
				return nil, nil
			}
			return nil, fmt.Errorf("parent table %s has no generated primary keys for %s referenced by %s.%s", fk.ToTable, fk.ToColumn, table, col.Name)
		}
		// Pick random parent primary key
		return parentVals[e.rand.Intn(len(parentVals))], nil
	}

	// 2. Enforce unique constraints on non-FK columns (e.g. unique phone, unique email)
	if col.IsUnique || col.IsPrimaryKey {
		maxRetries := 1000
		for r := 0; r < maxRetries; r++ {
			val := e.generateRawValue(table, col, sequentialID+r)
			if !e.isUniqueViolated(table, col.Name, val) {
				e.registerUnique(table, col.Name, val)
				return val, nil
			}
		}
		return nil, fmt.Errorf("could not generate unique value for %s.%s after %d retries", table, col.Name, maxRetries)
	}

	// 3. Regular Column generation
	return e.generateRawValue(table, col, sequentialID), nil
}

func (e *Engine) getUniqueFKValue(table string, colName string, parentTable string, parentCol string) (any, error) {
	key := fmt.Sprintf("%s.%s", table, colName)
	state, exists := e.uniqueFKStates[key]
	if !exists {
		parentVals := e.GetParentPKs(parentTable, parentCol)
		if len(parentVals) == 0 {
			return nil, fmt.Errorf("no parent values available for unique FK %s.%s", table, colName)
		}

		// Shuffle parent keys to make selection random and unique
		shuffled := make([]any, len(parentVals))
		copy(shuffled, parentVals)
		e.rand.Shuffle(len(shuffled), func(i, j int) {
			shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
		})

		state = &UniqueFKState{
			values: shuffled,
			index:  0,
		}
		e.uniqueFKStates[key] = state
	}

	if state.index >= len(state.values) {
		return nil, fmt.Errorf("exhausted parent keys for unique FK %s.%s (requested %d, parent has %d)", table, colName, state.index+1, len(state.values))
	}

	val := state.values[state.index]
	state.index++
	return val, nil
}

func (e *Engine) isUniqueViolated(table string, colName string, val any) bool {
	key := fmt.Sprintf("%s.%s", table, colName)
	if registry, exists := e.uniqueRegistry[key]; exists {
		return registry[val]
	}
	return false
}

func (e *Engine) registerUnique(table string, colName string, val any) {
	key := fmt.Sprintf("%s.%s", table, colName)
	if _, exists := e.uniqueRegistry[key]; !exists {
		e.uniqueRegistry[key] = make(map[any]bool)
	}
	e.uniqueRegistry[key][val] = true
}

// Localized dictionaries for high-quality mock data.
var (
	maleFirstNames = []string{"Alikhan", "Nurlan", "Askar", "Bauyrzhan", "Daniyar", "Arman", "Sanzhar", "Sultan", "Temirlan", "Madi", "Dias", "Abylay", "Rakhim", "Eldar", "Galymzhan", "Olzhas", "Daulet", "Kanat"}
	femaleFirstNames = []string{"Aruzhan", "Madina", "Aisha", "Diana", "Ayana", "Kamila", "Ademi", "Rayan", "Amina", "Zhansaya", "Aliya", "Assel", "Zarina", "Sabina", "Malika", "Akerke", "Inkar", "Tomiris"}
	maleLastNames = []string{"Askarov", "Nurpeisov", "Suleimenov", "Akhmetov", "Omarov", "Bolatov", "Sadykov", "Kadyrov", "Aliyev", "Karimov", "Serikov", "Tulegenov", "Muratov", "Dosanov", "Iskakov"}
	femaleLastNames = []string{"Askarova", "Nurpeisova", "Suleimenova", "Akhmetova", "Omarova", "Bolatova", "Sadykova", "Kadyrova", "Aliyeva", "Karimova", "Serikova", "Tulegenova", "Muratova", "Dosanova", "Iskakova"}

	phonePrefixes = []string{"700", "701", "702", "705", "707", "708", "747", "771", "775", "776", "777", "778"}
	
	words = []string{"lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipiscing", "elit", "sed", "do", "eiusmod", "tempor", "incididunt", "ut", "labore", "et", "dolore", "magna", "aliqua", "ut", "enim", "ad", "minim", "veniam", "quis", "nostrud", "exercitation", "ullamco", "laboris", "nisi", "ut", "aliquip", "ex", "ea", "commodo", "consequat"}
)

func (e *Engine) generateRawValue(table string, col db.Column, sequentialID int) any {
	nameLower := strings.ToLower(col.Name)

	// 1. Custom ENUM Handling
	if len(col.UDTName) > 0 {
		if enumVals, exists := e.schema.Enums[col.UDTName]; exists && len(enumVals) > 0 {
			return enumVals[e.rand.Intn(len(enumVals))]
		}
	}

	// 2. Kazakhstan BIN/IIN Semantic Rule
	if strings.Contains(nameLower, "iin") || strings.Contains(nameLower, "bin") {
		return e.generateKZIINorBIN()
	}

	// 3. Localized phone number
	if strings.Contains(nameLower, "phone") || strings.Contains(nameLower, "tel") || strings.Contains(nameLower, "mobile") {
		prefix := phonePrefixes[e.rand.Intn(len(phonePrefixes))]
		num := e.rand.Intn(9000000) + 1000000 // 7 digits
		return fmt.Sprintf("+7%s%d", prefix, num)
	}

	// 4. Financial Decimal/Money
	if strings.Contains(nameLower, "balance") || strings.Contains(nameLower, "amount") || strings.Contains(nameLower, "price") || strings.Contains(nameLower, "salary") {
		// Generate value between 1000.00 and 1,000,000.00
		val := float64(e.rand.Intn(99900000))/100.0 + 1000.0
		if strings.Contains(strings.ToLower(col.DataType), "int") {
			return int64(val)
		}
		return val
	}

	// 5. Localized email address
	if strings.Contains(nameLower, "email") || strings.Contains(nameLower, "mail") {
		fn := maleFirstNames[e.rand.Intn(len(maleFirstNames))]
		ln := maleLastNames[e.rand.Intn(len(maleLastNames))]
		return fmt.Sprintf("%s.%s%d@test.kz", strings.ToLower(fn), strings.ToLower(ln), sequentialID)
	}

	// 6. Localized first name
	if strings.Contains(nameLower, "first_name") || strings.Contains(nameLower, "fname") {
		if e.rand.Float32() < 0.5 {
			return maleFirstNames[e.rand.Intn(len(maleFirstNames))]
		}
		return femaleFirstNames[e.rand.Intn(len(femaleFirstNames))]
	}

	// 7. Localized last name
	if strings.Contains(nameLower, "last_name") || strings.Contains(nameLower, "lname") {
		if e.rand.Float32() < 0.5 {
			return maleLastNames[e.rand.Intn(len(maleLastNames))]
		}
		return femaleLastNames[e.rand.Intn(len(femaleLastNames))]
	}

	// 8. Localized full name
	if strings.Contains(nameLower, "full_name") || nameLower == "name" {
		if e.rand.Float32() < 0.5 {
			fn := maleFirstNames[e.rand.Intn(len(maleFirstNames))]
			ln := maleLastNames[e.rand.Intn(len(maleLastNames))]
			return fmt.Sprintf("%s %s", fn, ln)
		}
		fn := femaleFirstNames[e.rand.Intn(len(femaleFirstNames))]
		ln := femaleLastNames[e.rand.Intn(len(femaleLastNames))]
		return fmt.Sprintf("%s %s", fn, ln)
	}

	// 9. Bio / Text / Notes paragraph
	if strings.Contains(nameLower, "bio") || strings.Contains(nameLower, "desc") || strings.Contains(nameLower, "note") || strings.Contains(nameLower, "text") || strings.Contains(nameLower, "comment") {
		var wordList []string
		for i := 0; i < 15; i++ {
			wordList = append(wordList, words[e.rand.Intn(len(words))])
		}
		return strings.Join(wordList, " ")
	}

	// 10. General Data Type fallback generator
	dataTypeLower := strings.ToLower(col.DataType)
	if strings.Contains(dataTypeLower, "bool") {
		return e.rand.Float32() < 0.5
	}
	if strings.Contains(dataTypeLower, "int") {
		if col.IsPrimaryKey {
			return int64(sequentialID)
		}
		return int64(e.rand.Intn(100000))
	}
	if strings.Contains(dataTypeLower, "numeric") || strings.Contains(dataTypeLower, "double") || strings.Contains(dataTypeLower, "real") || strings.Contains(dataTypeLower, "decimal") {
		return float64(e.rand.Intn(1000000)) / 100.0
	}
	if strings.Contains(dataTypeLower, "time") || strings.Contains(dataTypeLower, "date") {
		// Timestamp in the last year
		offset := time.Duration(e.rand.Intn(365*24)) * time.Hour
		return time.Now().Add(-offset).Truncate(time.Microsecond)
	}

	// Text/Varchar default
	return fmt.Sprintf("mock_value_%d", sequentialID)
}

// generateKZIINorBIN computes a valid 12-digit IIN/BIN containing a valid checksum.
func (e *Engine) generateKZIINorBIN() string {
	for {
		// Generate birthday / registration elements
		year := e.rand.Intn(70) + 50 // YY (1950 - 2019)
		month := e.rand.Intn(12) + 1  // MM
		day := e.rand.Intn(28) + 1    // DD
		
		// Century/Gender or Legal Entity type
		typeDigit := e.rand.Intn(4) + 3 // 3, 4, 5, or 6
		
		// Random sequential counter
		seq := e.rand.Intn(10000)

		digits := make([]int, 12)
		yy := year % 100
		digits[0] = yy / 10
		digits[1] = yy % 10
		digits[2] = month / 10
		digits[3] = month % 10
		digits[4] = day / 10
		digits[5] = day % 10
		digits[6] = typeDigit
		digits[7] = seq / 1000
		digits[8] = (seq / 100) % 10
		digits[9] = (seq / 10) % 10
		digits[10] = seq % 10

		// Calculation sequence 1
		w1 := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
		sum := 0
		for i := 0; i < 11; i++ {
			sum += digits[i] * w1[i]
		}
		checksum := sum % 11

		// If checksum equals 10, use secondary weights
		if checksum == 10 {
			w2 := []int{3, 4, 5, 6, 7, 8, 9, 10, 11, 1, 2}
			sum2 := 0
			for i := 0; i < 11; i++ {
				sum2 += digits[i] * w2[i]
			}
			checksum = sum2 % 11
		}

		// If still 10, we discard this combination and regenerate
		if checksum < 10 {
			digits[11] = checksum
			var sb strings.Builder
			for _, d := range digits {
				sb.WriteString(fmt.Sprintf("%d", d))
			}
			return sb.String()
		}
	}
}
