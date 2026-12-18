package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type CompanySettings struct {
	ent.Schema
}

func (CompanySettings) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "company_settings"},
	}
}

func (CompanySettings) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("company_id").Optional().Nillable(),
		field.String("business_name").Default(""),
		field.String("address").Default(""),
		field.String("city").Default(""),
		field.String("state").Default(""),
		field.String("zip").Default(""),
		field.String("phone").Default(""),
		field.String("email").Default(""),
		field.String("tax_id").Default(""),
		field.String("default_tax_rate").Default("0"),
		field.String("invoice_prefix").Default("INV-"),
		field.Int64("next_invoice_number").Default(1),
		field.String("estimate_prefix").Default("EST-"),
		field.Int("default_due_days").Optional().Nillable(),
		field.String("default_invoice_notes").Default(""),
		field.String("default_estimate_notes").Default(""),
		field.String("estimate_terms").Default(""),
		field.String("default_line_description").Default(""),
		field.Int("estimate_valid_days").Optional().Nillable(),
		field.String("smtp_host").Default(""),
		field.Int("smtp_port").Default(587),
		field.String("smtp_user").Default(""),
		field.String("smtp_password").Default("").Sensitive(),
		field.String("smtp_from").Default(""),
		field.String("email_auto_cc").Default(""),
		field.Bool("email_tracking_enabled").Default(false),
		field.String("invoice_email_subject").Default("Invoice {invoice_number} from {business_name}"),
		field.String("invoice_email_body").Default("Hello {customer_name},\n\nPlease find invoice {invoice_number} attached.\n\nThank you,\n{business_name}"),
		field.String("estimate_email_subject").Default("Estimate {estimate_number} from {business_name}"),
		field.String("estimate_email_body").Default("Hello {customer_name},\n\nPlease find estimate {estimate_number} attached.\n\nThank you,\n{business_name}"),
		field.String("timezone").Default("UTC"),
		field.String("date_format").Default("Jan 2, 2006"),
		field.Int("password_min_length").Default(8),
		field.Bool("password_require_uppercase").Default(true),
		field.Bool("password_require_lowercase").Default(true),
		field.Bool("password_require_digit").Default(true),
		field.Bool("password_require_special").Default(true),
		field.String("invoice_color").Default("#1a56db"),
		field.String("invoice_footer").Default(""),
		field.String("invoice_logo_path").Default(""),
		field.String("invoice_payment_terms").Default("Net 30"),
		field.Bool("pdf_show_line_item_descriptions").Default(false),
		field.String("map_tile_url").Default("https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png"),
		field.String("geocoder_url").Default(""),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
