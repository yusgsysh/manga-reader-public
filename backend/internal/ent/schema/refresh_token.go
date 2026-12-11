package schema

import (
	"time"

	"manga-reader/internal/ident"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// RefreshToken is one rotating browser/API session credential. Only the
// SHA-256 hash of the opaque token is stored; the plaintext is returned once
// and carried in an HttpOnly cookie. A successful refresh deletes the old row
// and inserts its replacement, so a copied token cannot be replayed.
type RefreshToken struct {
	ent.Schema
}

// Annotations of the RefreshToken.
func (RefreshToken) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "refresh_token"},
	}
}

// Fields of the RefreshToken.
func (RefreshToken) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", ident.UUID{}).
			Default(uuidV7).
			SchemaType(uuidSchemaType),
		field.UUID("user_id", ident.UUID{}).
			SchemaType(uuidSchemaType),
		field.String("token_hash").
			NotEmpty().
			Unique().
			Sensitive(),
		// TokenVersion makes revocation explicit even if a stale row survives
		// a failed cleanup or a multi-instance race.
		field.Int("token_version").
			Default(0),
		field.Time("expires_at"),
		field.Time("created_at").
			Default(time.Now).
			Immutable(),
	}
}

// Indexes of the RefreshToken.
func (RefreshToken) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id"),
		index.Fields("expires_at"),
	}
}
