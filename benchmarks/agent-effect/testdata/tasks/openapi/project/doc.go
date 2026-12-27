// Package spec builds the OpenAPI document of the pet service.
package spec

import "github.com/getkin/kin-openapi/openapi3"

// NewDoc returns the document with the shared schemas.
func NewDoc(version string) *openapi3.T {
	return &openapi3.T{
		OpenAPI: "3.0.3",
		Info:    &openapi3.Info{Title: "Pets", Version: version},
		Paths:   openapi3.NewPaths(),
		Components: &openapi3.Components{
			Schemas: openapi3.Schemas{
				"Error": openapi3.NewSchemaRef("", ErrorSchema()),
			},
		},
	}
}

// ErrorSchema describes the error body.
func ErrorSchema() *openapi3.Schema {
	return &openapi3.Schema{
		Type:     &openapi3.Types{openapi3.TypeObject},
		Required: []string{"message"},
		Properties: openapi3.Schemas{
			"message": openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
		},
	}
}
