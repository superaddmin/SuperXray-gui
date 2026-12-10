package service

import (
	"fmt"
	"strconv"
)

// ReadSettings fills a caller-owned candidate from one committed database snapshot.
// Discard the candidate on error. Absent and legacy empty values use the same
// defaults as the individual setting getters.
func (s *SettingService) ReadSettings(text map[string]*string, flags map[string]*bool) error {
	keys := make([]string, 0, len(text)+len(flags))
	for key := range text {
		keys = append(keys, key)
	}
	for key := range flags {
		keys = append(keys, key)
	}
	rows, err := s.settings().GetMany(keys)
	if err != nil {
		return err
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		if _, exists := values[row.Key]; exists {
			continue
		}
		value := row.Value
		if fallback, ok := defaultForEmptySetting(row.Key, value); ok {
			value = fallback
		}
		values[row.Key] = value
	}
	for _, key := range keys {
		value, ok := values[key]
		if !ok {
			value, ok = defaultValueMap[key]
			if !ok {
				return fmt.Errorf("missing setting %s", key)
			}
		}
		if dst, ok := text[key]; ok {
			*dst = value
			continue
		}
		flag, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid boolean setting %s", key)
		}
		*flags[key] = flag
	}
	return nil
}
