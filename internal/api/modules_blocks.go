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
		out.Caption, out.Empty, out.Columns, out.Rows = &b.Caption, some(b.Empty), &b.Columns, new(mapAll(b.Rows, rowOut))
	case apigen.ModuleBlockKindForm:
		out.Fields, out.Buttons = new(mapAll(b.Fields, fieldOut)), new(mapAll(b.Buttons, buttonOut))
	case apigen.ModuleBlockKindButtons:
		out.Buttons = new(mapAll(b.Buttons, buttonOut))
	default:
		out.Text = &b.Text
		out.Tone = (*apigen.ModuleBlockTone)(some(b.Tone))
	}
	return out
}

func rowOut(r modules.Row) apigen.ModuleRow {
	return apigen.ModuleRow{Buttons: mapAll(r.Buttons, buttonOut), Cells: mapAll(r.Cells, func(c modules.Cell) apigen.ModuleCell {
		return apigen.ModuleCell{Text: c.Text, Note: some(c.Note), URL: some(c.URL), Tone: (*apigen.ModuleCellTone)(some(c.Tone))}
	})}
}

func fieldOut(f modules.Field) apigen.ModuleField {
	out := apigen.ModuleField{Name: f.Name, Label: f.Label, Type: apigen.ModuleFieldType(f.Type), Value: f.Value}
	if len(f.Options) > 0 {
		out.Options = new(mapAll(f.Options, func(o modules.Option) apigen.ModuleOption { return apigen.ModuleOption{Value: o.Value, Label: o.Label} }))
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
