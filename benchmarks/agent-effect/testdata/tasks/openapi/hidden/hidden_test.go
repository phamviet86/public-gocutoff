package spec

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestHiddenPetSchema(t *testing.T) {
	raw, err := json.Marshal(PetSchema())
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	const text = `{"type":"object","required":["petType","name"],
	"properties":{"petType":{"type":"string"},"name":{"type":"string","maxLength":64},"age":{"type":"integer","minimum":0,"maximum":40}},
	"discriminator":{"propertyName":"petType","mapping":{"cat":"#/components/schemas/Cat","dog":"#/components/schemas/Dog"}}}`
	if err := json.Unmarshal([]byte(text), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s", raw)
	}
}
