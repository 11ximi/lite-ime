package ipc

import (
	"log"
	"time"
)

// Flush synchronously writes any pending dirty userdict changes (call on app exit).
func (m *Manager) Flush() {
	m.mu.Lock()
	if m.udSaveTimer != nil {
		m.udSaveTimer.Stop()
		m.udSaveTimer = nil
	}
	m.udRetries = 0
	ud := m.ud
	m.mu.Unlock()
	// Save serializes with any in-flight timer and checks the store's dirty bit.
	if ud != nil {
		if err := ud.Save(); err != nil {
			log.Printf("lite-ime: save userdict failed: %v", err)
		}
	}
}

func (m *Manager) scheduleUserDictSaveLocked() {
	if m.ud == nil {
		return
	}
	m.udRetries = 3
	if m.udSaveTimer != nil {
		m.udSaveTimer.Reset(1500 * time.Millisecond)
		return
	}
	m.udSaveTimer = time.AfterFunc(1500*time.Millisecond, m.saveUserDict)
}

func (m *Manager) saveUserDict() {
	if err := m.ud.Save(); err != nil {
		log.Printf("lite-ime: save userdict failed: %v", err)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.udSaveTimer != nil && m.udRetries > 0 {
			m.udSaveTimer.Reset(time.Second << (3 - m.udRetries))
			m.udRetries--
		}
	}
}
