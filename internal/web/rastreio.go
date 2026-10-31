package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
)

// ─────────────────────────────────────────────────────────────
//  RASTREIO (rastreio.db): os km de cada AE, lidos da OpenTech a cada
//  consulta (rastreio.Coletor). O Mapa de Entregas mostra cada tipo de km
//  a quem tem o item na Administração do Mapa.
// ─────────────────────────────────────────────────────────────

// UsarRastreio liga o banco do rastreio (km no Mapa de Entregas).
func (s *Server) UsarRastreio(b *rastreio.Banco) { s.ras = b }

// UsarOpenTech liga a OpenTech ao Relatório de Km (a situação de cada AE).
func (s *Server) UsarOpenTech(f rastreio.FonteSituacao) { s.ot = f }

// handleRelatorioKm: o Relatório de Km do botão do Mapa (PDF), com a
// última consulta gravada e a situação de cada AE conferida na OpenTech.
func (s *Server) handleRelatorioKm(w http.ResponseWriter, r *http.Request) {
	if s.ras == nil {
		s.fail(w, r, &userMsg{"O rastreio não está ligado neste servidor."}, http.StatusNotFound)
		return
	}
	painel, err := rastreio.ViagensDoPainel(s.st)(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	u := userOf(r)
	rel, err := rastreio.GerarRelatorio(r.Context(), s.ras, s.ot, painel, u.Login, u.Nome, domain.Now())
	if errors.Is(err, rastreio.ErrSemConsulta) {
		s.fail(w, r, &userMsg{"Ainda não há consulta à OpenTech gravada: o relatório usa o km rodado das consultas."}, http.StatusConflict)
		return
	}
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="relatorio-km-`+rel.Em.Format("20060102-1504")+`.pdf"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(rel.PDF())
}

// avisoRastreio: o resumo de uma consulta para a notificação do Windows.
type avisoRastreio struct {
	ID     int64  `json:"id"`
	Titulo string `json:"titulo"`
	Texto  string `json:"texto"`
}

// AvisarRastreio manda o resumo da consulta às abas abertas de quem tem o
// item "AEs paradas e notificações" (o navegador mostra a notificação) e
// avisa o sino do painel de quem tem acesso total.
func (s *Server) AvisarRastreio(r rastreio.Resumo) {
	s.hub.AvisarConsulta()
	a := avisoRastreio{ID: r.Consulta, Titulo: "Rastreio OpenTech · " + r.Em.In(domain.Loc).Format("15:04")}
	switch {
	case r.Falha != "" && r.AEs == 0:
		a.Texto = "A consulta à OpenTech falhou: " + r.Falha
	case r.AEs == 0:
		a.Texto = "Consulta feita: nenhuma AE aberta para ler."
	default:
		a.Texto = "Consulta feita: " + plural(r.AEs, "AE lida", "AEs lidas")
		if r.Erros > 0 {
			a.Texto += ", " + plural(r.Erros, "com erro", "com erro")
		}
		a.Texto += "."
		if len(r.Paradas) > 0 {
			a.Texto += " Última posição sem atualização: " + strings.Join(r.Paradas, ", ") + "."
		}
	}
	if r.Painel != "" {
		a.Texto += " " + r.Painel
	}
	if a.ID == 0 {
		a.ID = r.Em.Unix()
	}
	b, err := json.Marshal(a)
	if err != nil {
		return
	}
	s.hub.AvisarRastreio(b)
}

func plural(n int, um, varios string) string {
	if n == 1 {
		return "1 " + um
	}
	return strconv.Itoa(n) + " " + varios
}

// emTransito: os status do mapa com o caminhão na estrada (Em viagem, que
// inclui Possível atraso, e Em atraso).
var emTransito = map[string]bool{string(domain.StEmViagem): true, string(domain.StEmAtraso): true}

// kmVisiveis: o que o usuário vê do rastreio no mapa (Administração do
// Mapa).
type kmVisiveis struct{ Percorrido, Calculado, Restante, Velocidade, Paradas bool }

func (k kmVisiveis) algum() bool   { return k.algumKm() || k.Paradas }
func (k kmVisiveis) algumKm() bool { return k.Percorrido || k.Calculado || k.Restante || k.Velocidade }

// mapaKm: os km e a velocidade no balão do caminhão, só o que o usuário vê.
type mapaKm struct {
	VePercorrido, VeCalculado, VeRestante, VeVelocidade bool
	Percorrido, Calculado, Restante                     string // "1.234,5 km" (vazio: sem valor)
	Velocidade                                          string // "72 km/h" (vazio: sem valor)
	Em                                                  string // horário da leitura ("29/10 14:20")
	Sem                                                 bool   // AE ainda sem leitura
}

// mapaParada: AE cuja Última posição (OpenTech) ficou com o mesmo horário
// entre as duas últimas consultas.
type mapaParada struct {
	AE, Desde string // Desde: horário da posição ("29/10 14:20")
}

// preencherKm põe a última leitura de cada viagem aberta nos cards (os
// tipos de km que o usuário vê) e lista as AEs em trânsito (Em viagem ou Em
// atraso) com a Última posição sem mudança de horário: no cliente o
// caminhão fica parado mesmo, e a concluída na OpenTech não é mais lida.
func (s *Server) preencherKm(ctx context.Context, v *mapaView, ve kmVisiveis) error {
	var aes []string
	porAE := map[string][]*mapaViagem{}
	for _, mv := range v.Viagens {
		ae := domain.AeKey(mv.AE)
		if mv.St.ID == "entregue" || ae == "" {
			continue
		}
		if porAE[ae] == nil {
			aes = append(aes, ae)
		}
		porAE[ae] = append(porAE[ae], mv)
	}
	ls, err := s.ras.UltimasLeituras(ctx, aes)
	if err != nil {
		return err
	}
	for _, ae := range aes {
		if l, mv := ls[ae], porAE[ae][0]; ve.Paradas && l.UltimaParada && !mv.Concluida && emTransito[mv.St.ID] {
			v.Paradas = append(v.Paradas, mapaParada{AE: mv.AE, Desde: domain.FmtDate(l.UltimaEm)})
		}
	}
	if !ve.algumKm() {
		return nil
	}
	for ae, mvs := range porAE {
		km := &mapaKm{VePercorrido: ve.Percorrido, VeCalculado: ve.Calculado, VeRestante: ve.Restante, VeVelocidade: ve.Velocidade, Sem: true}
		if l, ok := ls[ae]; ok {
			km.Sem, km.Em = false, domain.FmtDate(&l.LidaEm)
			km.Percorrido, km.Calculado, km.Restante = fmtKm(l.KmPercorrido), fmtKm(l.KmCalculado), fmtKm(l.KmRestante)
			if l.Velocidade != nil {
				km.Velocidade = domain.FormatNumberBR(*l.Velocidade, 0) + " km/h"
			}
		}
		for _, mv := range mvs {
			mv.Km = km
		}
	}
	return nil
}

func fmtKm(v *float64) string {
	if v == nil {
		return ""
	}
	return domain.FormatNumberBR(*v, 1) + " km"
}
