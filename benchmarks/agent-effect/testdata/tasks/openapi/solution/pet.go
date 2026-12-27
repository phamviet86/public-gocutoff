package spec

import "github.com/getkin/kin-openapi/openapi3"

// PetSchema describes a pet.
func PetSchema() *openapi3.Schema {
	return &openapi3.Schema{
		Type:     &openapi3.Types{openapi3.TypeObject},
		Required: []string{"petType", "name"},
		Properties: openapi3.Schemas{
			"petType": openapi3.NewSchemaRef("", openapi3.NewStringSchema()),
			"name":    openapi3.NewSchemaRef("", openapi3.NewStringSchema().WithMaxLength(64)),
			"age":     openapi3.NewSchemaRef("", openapi3.NewIntegerSchema().WithMin(0).WithMax(40)),
		},
		Discriminator: &openapi3.Discriminator{
			PropertyName: "petType",
			Mapping: map[string]openapi3.MappingRef{
				"cat": {Ref: "#/components/schemas/Cat"},
				"dog": {Ref: "#/components/schemas/Dog"},
			},
		},
	}
}
