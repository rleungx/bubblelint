package testframework

import (
	"reflect"
	"strings"
	"testing"
)

type Suite interface {
	Setup(*testing.T)
	Teardown(*testing.T)
}
type Base struct{}

func (Base) Setup(*testing.T)    {}
func (Base) Teardown(*testing.T) {}

func Run(t *testing.T, suite Suite) {
	typ, value := reflect.TypeOf(suite), reflect.ValueOf(suite)
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		if !strings.HasPrefix(name, "Test") {
			continue
		}
		method, ok := value.MethodByName(name).Interface().(func(*testing.T))
		if !ok {
			t.Fatalf("invalid test signature: %s", name)
		}
		t.Run(strings.TrimPrefix(name, "Test"), func(t *testing.T) {
			t.Cleanup(func() { suite.Teardown(t) })
			suite.Setup(t)
			method(t)
		})
	}
}
