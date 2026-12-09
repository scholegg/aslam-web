package web

import "html/template"

// Caminhos SVG compartilhados (os mesmos do painel e do dashboard antigos).
var icons = map[string]string{
	// painel
	"home":       `<path d="M4 11l8-7 8 7"/><path d="M6 10v9h12v-9"/>`,
	"calendar":   `<rect x="3" y="4" width="18" height="17" rx="2"/><path d="M3 9h18M8 2v4M16 2v4"/>`,
	"reports":    `<path d="M18 20V10M12 20V4M6 20v-6"/>`,
	"check":      `<path d="M22 11.08V12a10 10 0 11-5.93-9.14"/><path d="M22 4L12 14.01l-3-3"/>`,
	"truck":      `<path d="M1 3h15v13H1z"/><path d="M16 8h4l3 3v5h-7z"/><circle cx="5.5" cy="18.5" r="2.5"/><circle cx="18.5" cy="18.5" r="2.5"/>`,
	"warnCircle": `<circle cx="12" cy="12" r="9"/><path d="M12 8v4"/><path d="M12 16h.01"/>`,
	"clock":      `<circle cx="12" cy="12" r="9"/><path d="M12 7v5.5l3 1.5"/>`,
	"return":     `<path d="M9 14l-4-4 4-4"/><path d="M5 10h11a4 4 0 010 8h-1"/>`,
	"triangle":   `<path d="M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/>`,
	"x":          `<path d="M18 6L6 18M6 6l12 12"/>`,
	"search":     `<circle cx="11" cy="11" r="6.2"/><path d="M16 16l4 4"/>`,
	"eye":        `<path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z"/><circle cx="12" cy="12" r="3"/>`,
	"info":       `<circle cx="12" cy="12" r="9"/><path d="M12 10v6"/><path d="M12 7h.01" stroke-width="3"/>`,
	"user":       `<circle cx="12" cy="8" r="4"/><path d="M4 21c0-4 4-6 8-6s8 2 8 6"/>`,
	"logout":     `<path d="M9 21H5a2 2 0 01-2-2V5a2 2 0 012-2h4"/><path d="M16 17l5-5-5-5M21 12H9"/>`,
	"download":   `<path d="M12 3v12M7 10l5 5 5-5M4 20h16"/>`,
	"imprimir":   `<path d="M6 9V3h12v6"/><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"/><path d="M6 14h12v7H6z"/>`,
	"upload":     `<path d="M12 21V9M7 14l5-5 5 5M4 4h16"/>`,
	"copiar":     `<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h9"/>`,
	"lixeira":    `<path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/>`,
	"mais":       `<path d="M12 5v14M5 12h14"/>`,
	"editar":     `<path d="M4 20h4L19 9l-4-4L4 16v4zM13 7l4 4"/>`,
	"gravar":     `<path d="M5 4h11l3 3v13H5zM8 4v5h7V4M8 20v-6h8v6"/>`,
	"filtro":     `<path d="M3 5h18l-7 8.5V19l-4 2v-7.5z"/>`,
	"tabela":     `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18M3 15h18M9 4v16M15 4v16"/>`,
	"settings":   `<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 00.3 1.8l.1.1a2 2 0 11-2.8 2.8l-.1-.1a1.7 1.7 0 00-1.8-.3 1.7 1.7 0 00-1 1.5V21a2 2 0 11-4 0v-.1a1.7 1.7 0 00-1.1-1.5 1.7 1.7 0 00-1.8.3l-.1.1a2 2 0 11-2.8-2.8l.1-.1a1.7 1.7 0 00.3-1.8 1.7 1.7 0 00-1.5-1H3a2 2 0 110-4h.1a1.7 1.7 0 001.5-1.1 1.7 1.7 0 00-.3-1.8l-.1-.1a2 2 0 112.8-2.8l.1.1a1.7 1.7 0 001.8.3H9a1.7 1.7 0 001-1.5V3a2 2 0 114 0v.1a1.7 1.7 0 001 1.5 1.7 1.7 0 001.8-.3l.1-.1a2 2 0 112.8 2.8l-.1.1a1.7 1.7 0 00-.3 1.8V9a1.7 1.7 0 001.5 1H21a2 2 0 110 4h-.1a1.7 1.7 0 00-1.5 1z"/>`,
	"reload":     `<path d="M21 12a9 9 0 11-3-6.7"/><path d="M21 3v6h-6"/>`,
	"telaCheia":  `<path d="M8 3H5a2 2 0 00-2 2v3M21 8V5a2 2 0 00-2-2h-3M3 16v3a2 2 0 002 2h3M16 21h3a2 2 0 002-2v-3"/>`,
	"sairTela":   `<path d="M8 3v3a2 2 0 01-2 2H3M21 8h-3a2 2 0 01-2-2V3M3 16h3a2 2 0 012 2v3M16 21v-3a2 2 0 012-2h3"/>`,
	"back":       `<path d="M19 12H5M11 18l-6-6 6-6"/>`,
	"chevL":      `<path d="M15 18l-6-6 6-6"/>`,
	"chevR":      `<path d="M9 18l6-6-6-6"/>`,

	// dashboard (ICONS do dashboard.js)
	"caminhao":       `<path d="M1 3h15v13H1zM16 8h4l3 3v5h-7z"/>`,
	"casa":           `<path d="M4 11l8-7 8 7M6 10v9h12v-9"/>`,
	"descarga":       `<path d="M12 3v12M7 10l5 5 5-5M4 20h16"/>`,
	"relogio":        `<path d="M12 3a9 9 0 100 18 9 9 0 000-18zM12 7v5.5l3 1.5"/>`,
	"sino":           `<path d="M18 8a6 6 0 10-12 0c0 7-3 9-3 9h18s-3-2-3-9"/><path d="M13.7 21a2 2 0 01-3.4 0"/>`,
	"possivel":       `<path d="M12 8v4M12 16h.01M12 3a9 9 0 100 18 9 9 0 000-18z"/>`,
	"alerta":         `<path d="M10.3 3.9L1.8 18a2 2 0 001.7 3h16.9a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0zM12 9v4M12 17h.01"/>`,
	"entregue":       `<path d="M22 11v1a10 10 0 11-5.9-9.1M22 4L12 14l-3-3"/>`,
	"ok":             `<path d="M20 6L9 17l-5-5"/>`,
	"mercadoInterno": `<path d="M3 21V9l9-6 9 6v12M9 21v-6h6v6"/>`,
	"mercadoExterno": `<path d="M3 17l2-5h14l2 5M5 12V7h14v5M12 3v4M4 21h16"/>`,
	"dinheiro":       `<path d="M12 1v22M17 5H9.5a3.5 3.5 0 000 7h5a3.5 3.5 0 010 7H6"/>`,
	"devolucao":      `<path d="M9 14l-4-4 4-4M5 10h11a4 4 0 010 8h-1"/>`,
	"tendencia":      `<path d="M3 17l6-6 4 4 8-8"/>`,
	"situacao":       `<path d="M12 3a9 9 0 100 18 9 9 0 000-18zM12 3v9l6 4"/>`,
	"local":          `<path d="M12 21s7-6.3 7-11a7 7 0 10-14 0c0 4.7 7 11 7 11zM12 7.5a2.5 2.5 0 100 5 2.5 2.5 0 000-5z"/>`,
	"ranking":        `<path d="M4 20v-6M12 20V4M20 20v-10"/>`,
	"calendario":     `<path d="M8 2v4M16 2v4M3 9h18M3 4h18v17H3z"/>`,
	"lista":          `<path d="M4 6h16M4 12h16M4 18h10"/>`,
	"liberacao":      `<path d="M9 2h6M12 2v3M12 5a8.5 8.5 0 100 17 8.5 8.5 0 000-17zM12 9v4.5l3 2"/>`,
	"wms":            `<path d="M3 21V8l9-5 9 5v13"/><path d="M7 21v-8h10v8M7 17h10"/>`,
	"escolta":        `<path d="M12 3l8 3v6c0 4.6-3.4 8-8 9-4.6-1-8-4.4-8-9V6z"/><path d="M8.5 12l2.5 2.5 4.5-5"/>`,
	"averbacao":      `<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h4"/><path d="M14 3v5h5"/><path d="M14 3l5 5v3"/><path d="M17.5 13.5l3.5 1.4v2.6c0 2-1.5 3.4-3.5 4-2-.6-3.5-2-3.5-4v-2.6z"/><path d="M8.5 12h3.5M8.5 15.5h2.5"/>`,
	"carimbo":        `<path d="M9 3h6l-1 7h3a2 2 0 012 2v3H5v-3a2 2 0 012-2h3z"/><path d="M5 19h14"/>`,
	"mapa":           `<path d="M9 4L3 6v14l6-2 6 2 6-2V4l-6 2z"/><path d="M9 4v14M15 6v14"/>`,
	"chave":          `<circle cx="8" cy="15" r="4"/><path d="M11 12l9-9M17 6l2 2M14.5 8.5l2 2"/>`,
	"orcamento":      `<rect x="5" y="2" width="14" height="20" rx="2"/><path d="M8 6h8M8 11h.01M12 11h.01M16 11h.01M8 15h.01M12 15h.01M16 15h.01M8 19h.01M12 19h4"/>`,
}

func iconSVG(name string) template.HTML {
	return template.HTML(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + icons[name] + `</svg>`)
}
