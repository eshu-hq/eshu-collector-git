// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package docs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

func buildTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func buildTestTarGz(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range entries {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestDocumentationAllFormatsEmitEnvelopes(t *testing.T) {
	t.Parallel()

	repo := repositoryidentity.Metadata{
		ID:        "repository:r_12345678",
		Name:      "orders",
		RemoteURL: "https://github.com/acme/orders",
	}
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	docxBytes := buildTestZip(t, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Orders Architecture</w:t></w:r></w:p><w:p><w:r><w:t>Handles checkout flow for https://orders.internal/api</w:t></w:r></w:p></w:body></w:document>`,
	})

	pptxBytes := buildTestZip(t, map[string]string{
		"[Content_Types].xml":             `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/><Override PartName="/ppt/slides/slide1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/></Types>`,
		"_rels/.rels":                     `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="ppt/presentation.xml"/></Relationships>`,
		"ppt/presentation.xml":            `<?xml version="1.0" encoding="UTF-8"?><p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/></Relationships>`,
		"ppt/slides/slide1.xml":           `<?xml version="1.0" encoding="UTF-8"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Release Overview</a:t></a:r></a:p><a:p><a:r><a:t>Zero downtime rollouts</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
	})

	xlsxBytes := buildTestZip(t, map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Services" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<?xml version="1.0" encoding="UTF-8"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>Service</t></si><si><t>Owner</t></si><si><t>orders-api</t></si><si><t>team-orders</t></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row><row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2" t="s"><v>3</v></c></row></sheetData></worksheet>`,
	})

	zipArchive := buildTestZip(t, map[string]string{
		"docs/runbook.md": "# Runbook\n\nRestart orders-api safely.\n",
		"docs/notes.txt":  "On-call escalation notes.\n",
	})
	tarGzArchive := buildTestTarGz(t, map[string]string{
		"bundle/readme.md": "# Bundle\n\nDeployment checklist.\n",
	})

	cases := []struct {
		rel  string
		body []byte
	}{
		{"docs/arch.docx", docxBytes},
		{"docs/deck.pptx", pptxBytes},
		{"docs/inventory.xlsx", xlsxBytes},
		{"docs/services.csv", []byte("service,tier,owner\norders-api,tier-1,team-orders\nbilling-api,tier-1,team-billing\n")},
		{"docs/services.tsv", []byte("service\ttier\towner\norders-api\ttier-1\tteam-orders\n")},
		{"docs/flow.mmd", []byte("flowchart LR\n  Gateway[API Gateway] --> Orders[Orders Service]\n  Orders --> DB[(Orders Postgres)]\n")},
		{"docs/seq.puml", []byte("@startuml\nClient -> OrdersAPI : POST /orders\nOrdersAPI -> Postgres : INSERT\n@enduml\n")},
		{"docs/arch.drawio", []byte(`<mxfile><diagram name="Arch"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="2" value="Orders API" parent="1"/><mxCell id="3" value="Postgres" parent="1"/><mxCell id="4" source="2" target="3" edge="1" parent="1"/></root></mxGraphModel></diagram></mxfile>`)},
		{"docs/bundle.zip", zipArchive},
		{"docs/bundle.tar.gz", tarGzArchive},
		{"api/openapi.yaml", []byte("openapi: 3.0.3\ninfo:\n  title: Orders\n  version: 1.0.0\npaths:\n  /orders:\n    get:\n      summary: List orders\n")},
		{"api/schema.graphql", []byte("type Query {\n  order(id: ID!): Order\n}\ntype Order {\n  id: ID!\n}\n")},
		{"docs/guide.html", []byte("<html><head><title>Guide</title></head><body><h1>Orders</h1><p>See <a href=\"https://docs.example.com/orders\">docs</a>.</p></body></html>")},
		{"docs/analysis.ipynb", []byte(`{"cells":[{"cell_type":"markdown","source":["# Analysis\n","Throughput report."]},{"cell_type":"code","source":["print('ok')"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}`)},
		{"docs/runbook.md", []byte("# Runbook\n\nDeploy `orders-api` via Helm.\n\nSee [Grafana](https://grafana.example.com/d/orders).\n")},
		{"docs/plain.txt", []byte("Orders service operational guide.\n")},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.rel, func(t *testing.T) {
			t.Parallel()
			envs, ok := GitDocumentationEnvelopesForContentFile(
				context.Background(),
				"/repo",
				repo,
				"scope:orders",
				"gen-1",
				now,
				tc.rel,
				"digest-"+tc.rel,
				"deadbeef",
				tc.body,
				true,
			)
			if !ok || len(envs) == 0 {
				t.Fatalf("GitDocumentationEnvelopesForContentFile(%q) = (ok=%v, len=%d), want ok and >= 1", tc.rel, ok, len(envs))
			}
		})
	}
}
