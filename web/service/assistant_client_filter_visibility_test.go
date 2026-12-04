package service

import (
	"context"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantFilterToggleTargetsObservedClientTable(t *testing.T) {
	s := AssistantScreen{Page: "inbounds", Pages: []string{"clients", "inbounds"}}
	const goal = "Покажи фильтры столбцов в статистике клиентов"
	r, ok, e := assistantClientFilterVisibility(context.Background(), 1, goal, s, "ru")
	if e != nil || !ok || r.Page != "clients" || !r.Inspect {
		t.Fatal(r, e)
	}
	if _, ok, _ := assistantClientFilterVisibility(context.Background(), 1, "Покажи фильтры столбцов", s, "ru"); ok {
		t.Fatal("intercepted a different table")
	}
	s.Page = "clients"
	off := false
	s.Controls = []string{"toggle · Показать фильтры столбцов"}
	s.Observations = []assistantControlState{{Control: 1, Type: "pressed", Checked: &off, Label: "Показать фильтры столбцов"}}
	r, ok, e = assistantClientFilterVisibility(context.Background(), 1, goal, s, "ru")
	if e != nil || !ok || r.Control != 1 || r.Value != "true" {
		t.Fatal(r, e)
	}
	for _, q := range []string{"Как показать фильтры столбцов?", "Скрой фильтры столбцов и удали клиента", "не включай фильтры столбцов"} {
		if _, ok, _ := assistantClientFilterVisibility(context.Background(), 1, q, s, "ru"); ok {
			t.Fatal(q)
		}
	}
	s.Controls[0] = "manual · Показать фильтры столбцов"
	r, _, _ = assistantClientFilterVisibility(context.Background(), 1, goal, s, "ru")
	if r.Control != 0 {
		t.Fatal("manual control selected")
	}
}

func TestClientFilterReadWaitsForNativeSave(t *testing.T) {
	testdb.New(t)
	s := SettingService{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.SetUIPreferenceForUser(3, "clientsTablePrefs", `{"v":2,"filtersVisible":false}`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(400 * time.Millisecond)
		done <- s.SetUIPreferenceForUser(3, "clientsTablePrefs", `{"v":2,"filtersVisible":true}`)
	}()
	ok, err := waitForClientFilterPreference(ctx, 3, true)
	if saveErr := <-done; saveErr != nil {
		t.Fatal(saveErr)
	}
	if err != nil || !ok {
		t.Fatal("did not verify debounced native save", err)
	}
}
