package provider

import "reflect"

// Capabilities lets a dynamic provider expose only the interfaces that its
// installed module supports. Native providers use ordinary type assertions.
type Capabilities interface {
	Capability(reflect.Type) any
}

func As[T any](p any) (T, bool) {
	if source, ok := p.(Capabilities); ok {
		p = source.Capability(reflect.TypeFor[T]())
	}
	v, ok := p.(T)
	return v, ok
}
