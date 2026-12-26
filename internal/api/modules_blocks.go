package api

import (
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/modules"
)

// The client has checked kinds, tones and links. Here lists only become lists, never null.

func blockOut(b modules.Block) apigen.ModuleBlock {
	out := apigen.ModuleBlock{Kind: apigen.ModuleBlockKind(b.Kind)}
	switch out.Kind {
	case apigen.ModuleBlockKindTable:
		out.Caption, out.Empty, out.Columns, out.Rows = &b.Caption, notEmpty(b.Empty), &b.Columns, ptr(mapAll(b.Rows, rowOut))
	case apigen.ModuleBlockKindForm:
		out.Fields, out.Buttons = ptr(mapAll(b.Fields, fieldOut)), ptr(mapAll(b.Buttons, buttonOut))
	case apigen.ModuleBlockKindButtons:
		out.Buttons = ptr(mapAll(b.Buttons, buttonOut))
	default:
		out.Text = &b.Text
		out.Tone = (*apigen.ModuleBlockTone)(notEmpty(b.Tone))
	}
	return out
}

func notEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func rowOut(r modules.Row) apigen.ModuleRow {
	return apigen.ModuleRow{Buttons: mapAll(r.Buttons, buttonOut), Cells: mapAll(r.Cells, func(c modules.Cell) apigen.ModuleCell {
		return apigen.ModuleCell{Text: c.Text, Note: notEmpty(c.Note), URL: notEmpty(c.URL), Tone: (*apigen.ModuleCellTone)(notEmpty(c.Tone))}
	})}
}

func fieldOut(f modules.Field) apigen.ModuleField {
	out := apigen.ModuleField{Name: f.Name, Label: f.Label, Type: apigen.ModuleFieldType(f.Type), Value: f.Value}
	if len(f.Options) > 0 {
		out.Options = ptr(mapAll(f.Options, func(o modules.Option) apigen.ModuleOption { return apigen.ModuleOption{Value: o.Value, Label: o.Label} }))
	}
	return out
}

func buttonOut(b modules.Button) apigen.ModuleButton {
	args := b.Args
	if args == nil {
		args = map[string]string{}
	}
	return apigen.ModuleButton{Label: b.Label, Action: b.Action, Args: args, Primary: &b.Primary, Danger: &b.Danger}
}
