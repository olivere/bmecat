package bmecat2005

import (
	"encoding/xml"
	"testing"
)

func TestMarshalUDX(t *testing.T) {
	udx := &UserDefinedExtensions{}
	udx.Fields.Add("SYSTEM.CUSTOM_FIELD1", "A")
	udx.Fields.Add("SYSTEM.CUSTOM_FIELD5", "E")
	if want, have := 2, len(udx.Fields); want != have {
		t.Fatalf("want len = %d, have: %d", want, have)
	}
	out, err := xml.Marshal(udx)
	if err != nil {
		t.Fatal(err)
	}
	expected := `<USER_DEFINED_EXTENSIONS><UDX.SYSTEM.CUSTOM_FIELD1>A</UDX.SYSTEM.CUSTOM_FIELD1><UDX.SYSTEM.CUSTOM_FIELD5>E</UDX.SYSTEM.CUSTOM_FIELD5></USER_DEFINED_EXTENSIONS>`
	if want, have := expected, string(out); want != have {
		t.Fatalf("want:\n%v\nhave:\n%v", want, have)
	}
}

func TestMarshalRawUDX(t *testing.T) {
	udx := &UserDefinedExtensions{}
	udx.Fields.AddRaw("SYSTEM.CUSTOM_FIELD1", "<ID>A</ID><VALUE>Value</VALUE>")
	udx.Fields.AddRaw("SYSTEM.CUSTOM_FIELD5", "E")
	if want, have := 2, len(udx.Fields); want != have {
		t.Fatalf("want len = %d, have: %d", want, have)
	}
	out, err := xml.Marshal(udx)
	if err != nil {
		t.Fatal(err)
	}
	expected := `<USER_DEFINED_EXTENSIONS><UDX.SYSTEM.CUSTOM_FIELD1><ID>A</ID><VALUE>Value</VALUE></UDX.SYSTEM.CUSTOM_FIELD1><UDX.SYSTEM.CUSTOM_FIELD5>E</UDX.SYSTEM.CUSTOM_FIELD5></USER_DEFINED_EXTENSIONS>`
	if want, have := expected, string(out); want != have {
		t.Fatalf("want:\n%v\nhave:\n%v", want, have)
	}
}

func TestUnmarshalUDX(t *testing.T) {
	input := `<USER_DEFINED_EXTENSIONS><UDX.SYSTEM.CUSTOM_FIELD1>A</UDX.SYSTEM.CUSTOM_FIELD1><UDX.SYSTEM.CUSTOM_FIELD5>E</UDX.SYSTEM.CUSTOM_FIELD5><UDX.WALLMEDIEN.PROPERTIES><UDX.WALLMEDIEN.PROPERTY><UDX.WALLMEDIEN.PROPERTY.NAME>EXTCONFIGFORM</UDX.WALLMEDIEN.PROPERTY.NAME><UDX.WALLMEDIEN.PROPERTY.VALUE>ADV_Relevanz</UDX.WALLMEDIEN.PROPERTY.VALUE></UDX.WALLMEDIEN.PROPERTY></UDX.WALLMEDIEN.PROPERTIES></USER_DEFINED_EXTENSIONS>`
	udx := &UserDefinedExtensions{}
	err := xml.Unmarshal([]byte(input), udx)
	if err != nil {
		t.Fatal(err)
	}

	s, ok := udx.Fields.Get("SYSTEM.CUSTOM_FIELD1")
	if !ok {
		t.Fatalf("expected to find UDX field %q", "SYSTEM.CUSTOM_FIELD1")
	}
	if want, have := "A", s; want != have {
		t.Fatalf("want %q, have %q", want, have)
	}

	s, ok = udx.Fields.Get("SYSTEM.CUSTOM_FIELD5")
	if !ok {
		t.Fatalf("expected to find UDX field %q", "SYSTEM.CUSTOM_FIELD5")
	}
	if want, have := "E", s; want != have {
		t.Fatalf("want %q, have %q", want, have)
	}

	s, ok = udx.Fields.GetInnerXML("WALLMEDIEN.PROPERTIES")
	if !ok {
		t.Fatalf("expected to find UDX field %q", "WALLMEDIEN.PROPERTIES")
	}
	if want, have := `<UDX.WALLMEDIEN.PROPERTY><UDX.WALLMEDIEN.PROPERTY.NAME>EXTCONFIGFORM</UDX.WALLMEDIEN.PROPERTY.NAME><UDX.WALLMEDIEN.PROPERTY.VALUE>ADV_Relevanz</UDX.WALLMEDIEN.PROPERTY.VALUE></UDX.WALLMEDIEN.PROPERTY>`, s; want != have {
		t.Fatalf("want %q, have %q", want, have)
	}
}

func TestMarshalUDXNames(t *testing.T) {
	for name, valid := range map[string]bool{
		"":                        true,
		"1ST-FIELD":               true,
		"GRÖSSE":                  true,
		"A B":                     false,
		"A><ARTICLE></ARTICLE><X": false,
		"A/":                      false,
	} {
		for _, raw := range []bool{false, true} {
			udx := &UserDefinedExtensions{Fields: UserDefinedExtensionFields{{Name: name, Value: "a\nb", Raw: raw}}}
			out, err := xml.Marshal(udx)
			if !valid {
				if err == nil {
					t.Errorf("%q, raw %v: want an error, have %s", name, raw, out)
				}
				continue
			}
			if err != nil {
				t.Errorf("%q, raw %v: %v", name, raw, err)
			}
			want := "<USER_DEFINED_EXTENSIONS><UDX." + name + ">a\nb</UDX." + name + "></USER_DEFINED_EXTENSIONS>"
			if string(out) != want {
				t.Errorf("%q, raw %v: want %s, have %s", name, raw, want, out)
			}
		}
	}
}
