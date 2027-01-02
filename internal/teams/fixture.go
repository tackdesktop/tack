package teams

import (
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Fixture is a made-up tenant, "Contoso", in the shape Teams' chat
// service uses. The people, messages and addresses are all invented.
func Fixture(now time.Time) Tenant {
	mri := func(n int) string { return fmt.Sprintf("8:orgid:00000000-0000-0000-0000-%012d", n) }
	const (
		eu = iota + 1
		ana
		bruno
		carla
		diego
		elisa
		fabio
	)
	t := Tenant{Name: "Contoso", Domain: "contoso", Self: mri(eu), Messages: map[string][]Message{}, Unread: map[string]int{}}
	t.Folders = []Folder{{ID: "favoritos", Favorites: true, Convs: []string{"19:eng-incidentes@thread.tacv2"}},
		{ID: "meus", Name: "Plantão", Convs: []string{"19:eng-alertas@thread.tacv2", "19:grupo-app-loja@thread.v2"}}}
	names := map[int]string{}
	add := func(n int, name, title, presence string) {
		names[n] = name
		t.Users = append(t.Users, User{MRI: mri(n), Name: name, Title: title, Presence: presence,
			Email: strings.ReplaceAll(slug(name), "-", ".") + "@contoso.example"})
	}
	const robo = "28:alertas"
	t.Users = append(t.Users, User{MRI: robo, Name: "Alertas"})
	add(eu, "Alex Exemplo", "Engenharia", "Available")
	add(ana, "Ana Modelo", "Produto", "Available")
	add(bruno, "Bruno Amostra", "Engenharia", "Busy")
	add(carla, "Carla Teste", "Vendas", "InAMeeting")
	add(diego, "Diego Fictício", "Infraestrutura", "Away")
	add(elisa, "Elisa Rascunho", "Design", "Available")
	add(fabio, "Fábio Protótipo", "Dados", "Offline")

	thread := func(s string) string { return "19:" + s + "@thread.tacv2" }
	const (
		engGeral, engDeploy, engInc = "eng-geral", "eng-deploys", "eng-incidentes"
		venGeral, venRegras         = "ven-geral", "ven-regras"
	)
	t.Teams = []Team{
		{Name: "Engenharia", Channels: []Channel{
			{ID: thread(engGeral), Name: "Geral", Description: "Avisos do time", Tabs: []Tab{
				{ID: "tab-1", Name: "Painel do time", Link: "https://contoso.example/painel"}, {ID: "tab-2", Name: "Planejamento"}}},
			{ID: thread(engDeploy), Name: "Deploys", Description: "O que subiu e quando"},
			{ID: thread("eng-alertas"), Name: "Alertas", Description: "O que o monitoramento avisa"},
			{ID: thread(engInc), Name: "Incidentes", Description: "Só incidente em andamento", Private: true, Members: []string{mri(eu), mri(bruno), mri(diego)}},
		}},
		{Name: "Vendas", Channels: []Channel{
			{ID: thread(venGeral), Name: "Geral", Description: "Conversas da área"},
			{ID: thread(venRegras), Name: "Regras de Negócio", Description: "Dúvidas sobre regra e cálculo"},
		}},
	}
	dm := func(n int) string {
		return "19:" + strings.TrimPrefix(mri(eu), "8:orgid:") + "_" + strings.TrimPrefix(mri(n), "8:orgid:") + "@unq.gbl.spaces"
	}
	grupo, semNome, robot := "19:grupo-app-loja@thread.v2", "19:grupo-sem-nome@thread.v2", "19:alertas-app@unq.gbl.spaces"
	t.Chats = []Chat{
		{ID: dm(ana), Members: []string{mri(eu), mri(ana)}},
		{ID: dm(bruno), Members: []string{mri(eu), mri(bruno)}},
		{ID: dm(elisa), Members: []string{mri(eu), mri(elisa)}},
		{ID: grupo, Topic: "App da loja", Members: []string{mri(eu), mri(ana), mri(elisa), mri(bruno)}},
		{ID: "19:meeting_plan@thread.v2", Topic: "Planejamento da quinzena", Meeting: true, Join: "https://teams.microsoft.com/l/meetup-join/exemplo/0", Members: []string{mri(eu), mri(ana), mri(carla)}},
		{ID: notesID, Direct: true, Members: []string{mri(eu)}},
		{ID: semNome, Members: []string{mri(eu), mri(carla), mri(fabio)}},
		{ID: robot, Members: []string{mri(eu), robo}},
	}

	used := map[int64]bool{}
	type opt func(*Message)
	// msg adds a message sent ago before now and returns its id.
	msg := func(conv string, from int, ago time.Duration, content string, opts ...opt) string {
		ms := now.Add(-ago).UnixMilli()
		for used[ms] {
			ms++
		}
		used[ms] = true
		m := Message{ID: strconv.FormatInt(ms, 10), From: "https://emea.ng.msg.teams.microsoft.com/v1/users/ME/contacts/" + mri(from),
			ConversationLink: "https://emea.ng.msg.teams.microsoft.com/v1/users/ME/conversations/" + conv,
			MessageType:      "RichText/Html", ContentType: "text", Content: content, IMDisplayName: names[from]}
		for _, o := range opts {
			o(&m)
		}
		t.Messages[conv] = append(t.Messages[conv], m)
		return m.ID
	}
	em := func(root string) opt {
		return func(m *Message) { m.ConversationLink += ";messageid=" + root }
	}
	assunto := func(s string) opt { return func(m *Message) { m.Properties.Subject = s } }
	reage := func(key string, who ...int) opt {
		return func(m *Message) {
			e := Emotion{Key: key}
			for _, w := range who {
				e.Users = append(e.Users, EmotionUser{MRI: mri(w), Time: now.UnixMilli()})
			}
			m.Properties.Emotions = append(m.Properties.Emotions, e)
		}
	}
	// cita declares the people the content's mention spans point at.
	cita := func(who ...int) opt {
		return func(m *Message) {
			var ms []Mention
			for i, w := range who {
				ms = append(ms, Mention{Type: mentionType, ItemID: i, MRI: mri(w), MentionType: "person", DisplayName: names[w]})
			}
			b, _ := json.Marshal(ms)
			m.Properties.Mentions = string(b)
		}
	}
	at := func(i, who int) string {
		return `<span itemscope="" itemtype="` + mentionType + `" itemid="` + strconv.Itoa(i) + `">` + html.EscapeString(names[who]) + `</span>`
	}
	tipo := func(s string) opt { return func(m *Message) { m.MessageType = s } }
	const h, d = time.Hour, 24 * time.Hour

	c := thread(engGeral)
	r := msg(c, ana, 2*d, `<p>A partir de segunda a <strong>daily</strong> passa para as 10h.</p><p>Quem tiver conflito me avisa por aqui.</p>`,
		assunto("Mudança no horário da daily"), reage("like", bruno, eu, diego), reage("heart", elisa))
	msg(c, bruno, 2*d-10*time.Minute, `<p>Por mim ótimo 👍</p>`, em(r))
	msg(c, eu, 2*d-20*time.Minute, `<p>Também consigo</p>`, em(r))
	msg(c, ana, 2*d-25*time.Minute, `<p>Fechado então, atualizei o convite</p>`, em(r), reage("like", eu))
	msg(c, elisa, 5*h, `<p>Subi a nova versão do guia de componentes: <a href="https://contoso.example/guia">contoso.example/guia</a></p>`, reage("1f680_rocket", ana, eu))
	msg(c, bruno, 40*time.Minute, `<p>`+at(0, eu)+` consegue olhar o PR do cálculo de frete hoje?</p>`, cita(eu))
	t.Unread[c] = 1

	c = thread(engDeploy)
	r = msg(c, diego, 26*h, `<p>Subiu a <strong>v2.14.0</strong> em produção:</p><ul><li>novo cálculo de desconto</li><li>correção do timeout na busca</li><li>dependências atualizadas<ul><li>só as de segurança</li></ul></li></ul>`,
		assunto("Deploy v2.14.0"), reage("like", ana, bruno))
	msg(c, bruno, 25*h, `<p>Tudo verde por aqui</p>`, em(r))
	msg(c, diego, 3*h, `<p>Para conferir a versão no ar:</p><pre class="language-bash" itemid="codeBlockEditor-1"><code>curl -s https://api.contoso.example/version<br>{"version":"2.14.1"}</code></pre>`)

	c = thread(engInc)
	r = msg(c, diego, 90*time.Minute, `<p>Fila de pedidos acumulando desde <strong>13h40</strong>. Estou olhando.</p>`, assunto("Fila de pedidos parada"), reage("surprised", bruno))
	msg(c, bruno, 85*time.Minute, `<p>Vi conexão esgotada no banco, bate com o horário</p>`, em(r))
	msg(c, diego, 70*time.Minute, `<p>Aumentei o pool, a fila está <em>drenando</em></p>`, em(r), reage("like", bruno, eu))
	msg(c, diego, 50*time.Minute, `<p>`+at(0, eu)+` normalizou. Escrevo o resumo amanhã.</p>`, em(r), cita(eu))

	c = thread(venGeral)
	msg(c, carla, 30*h, `<p>Bom dia! A planilha de pendências da semana está na aba Arquivos.</p>`)
	msg(c, fabio, 6*h, `<p>O painel de vendas agora atualiza de <s>hora em hora</s> 15 em 15 minutos.</p>`, reage("heart", carla), reage("like", eu, ana))
	t.Unread[c] = 1

	c = thread(venRegras)
	r = msg(c, carla, 28*h, `<p>Quando o cliente troca um item depois de pagar, o cupom antigo continua valendo?</p>`, assunto("Cupom na troca de item"))
	msg(c, ana, 27*h, `<p>Não. Vale o do pedido novo, a partir da data dele.</p>`, em(r), reage("like", carla))

	c = dm(ana)
	msg(c, ana, 4*h, `<p>Oi! Você viu o protótipo novo?</p>`)
	first := msg(c, eu, 4*h-3*time.Minute, `<p>Vi sim, ficou bem melhor</p>`, reage("laugh", ana))
	msg(c, ana, 3*h, `<blockquote itemscope="" itemtype="`+replyType+`" itemid="`+first+`"><strong itemprop="mri" itemid="`+mri(eu)+`">`+names[eu]+`</strong><span itemprop="time" itemid="`+first+`"></span><p itemprop="preview">Vi sim, ficou bem melhor</p></blockquote><p>Boa! Então sigo com essa versão</p>`)
	msg(c, ana, 12*time.Minute, `<p>Consegue falar 5 min hoje à tarde?</p>`)
	t.Unread[c] = 1

	c = dm(bruno)
	msg(c, bruno, 22*h, `<p>Aquele <code>null</code> no payload era do nosso lado mesmo, já corrigi</p>`, reage("like", eu))
	msg(c, eu, 21*h, `<p>Valeu!</p>`)

	c = dm(elisa)
	msg(c, elisa, 50*h, `<p>Te mandei os ícones novos</p>`)

	c = grupo
	msg(c, elisa, 7*h, `<p>Ajustei a tela de busca com o que combinamos:</p><ol><li>resumo no topo</li><li>botão fixo embaixo</li><li>erro perto do campo</li></ol>`, reage("heart", ana, bruno))
	msg(c, bruno, 6*h, `<p>Ficou ótimo, começo amanhã</p>`)
	msg(c, ana, 2*h, `<p>📞 Reunião iniciada: <b>Alinhamento do app</b>. <a href="https://teams.microsoft.com/l/meetup-join/exemplo">Entrar pelo Teams web</a></p>`, tipo("ThreadActivity/CallStarted"))
	t.Unread[c] = 1

	c = semNome
	msg(c, fabio, 31*h, `<p>Carla, os números batem com os seus?</p>`)
	msg(c, carla, 30*h, `<p>Batem, pode publicar</p>`, reage("like", fabio))
	// what apps, files and links look like: read the way the real ones are
	raw := func(conv, from string, ago time.Duration, kind, content string, props map[string]any) {
		b, err := json.Marshal(map[string]any{"id": strconv.FormatInt(now.Add(-ago).UnixMilli(), 10), "from": from, "conversationLink": "https://contoso.example/v1/users/ME/conversations/" + conv, "messagetype": kind, "content": content, "properties": props})
		if err != nil {
			panic(err)
		}
		var r rawMessage
		if err := json.Unmarshal(b, &r); err != nil {
			panic(err)
		}
		if m, _, ok := r.message(); ok {
			t.Messages[conv] = append(t.Messages[conv], m)
		}
	}
	card := func(kind, content string) map[string]any {
		return map[string]any{"cards": `[{"contentType":"` + kind + `","content":` + content + `}]`}
	}
	const connector, adaptive = "application/vnd.microsoft.teams.card.o365connector", "application/vnd.microsoft.card.adaptive"
	c = thread("eng-alertas")
	cell := func(s string) string { return `{"items":[{"type":"TextBlock","text":"` + s + `"}]}` }
	row := func(name, errs, p95 string) string {
		return `{"type":"TableRow","cells":[` + cell(name) + `,` + cell(errs) + `,` + cell(p95) + `]}`
	}
	raw(c, robo, 4*h, "RichText/Html", "", card(adaptive, `{"type":"AdaptiveCard","body":[{"type":"TextBlock","text":"Resumo da manhã","weight":"Bolder","size":"Medium"},
		{"type":"Table","columns":[{"width":2},{"width":1,"horizontalCellContentAlignment":"right"},{"width":1,"horizontalCellContentAlignment":"right"}],"rows":[`+
		row("Serviço", "Erros", "p95")+`,`+row("[busca-api](https://contoso.example/busca)", "**12**", "340 ms")+`,`+row("pedidos-api", "0", "120 ms")+`]},
		{"type":"ColumnSet","columns":[{"type":"Column","items":[{"type":"TextBlock","text":"Plantão"},{"type":"TextBlock","text":"Próxima troca"}]},{"type":"Column","items":[{"type":"TextBlock","text":"Diego Fictício"},{"type":"TextBlock","text":"18:00"}]}]}]}`))
	raw(c, robo, 3*h, "RichText/Html", "", card(connector, `{"themeColor":"E01E5A","title":"[CRÍTICO] Latência alta na API de busca","text":"p95 acima de **2s** por 5 minutos",
		"sections":[{"facts":[{"name":"Serviço","value":"busca-api"},{"name":"Ambiente","value":"produção"},{"name":"p95","value":"2,8 s"},{"name":"Início","value":"14:02"}]}],
		"potentialAction":[{"name":"Abrir painel","targets":[{"uri":"https://contoso.example/painel"}]},{"name":"Reconhecer","targets":[{"uri":"https://contoso.example/ack"}]}]}`))
	raw(c, robo, 2*h, "RichText/Html", "", card(connector, `{"themeColor":"2EB67D","title":"[RESOLVIDO] Latência alta na API de busca","text":"Normalizou depois de 38 minutos"}`))
	raw(c, robo, time.Hour, "RichText/Html", "", card(adaptive, `{"type":"AdaptiveCard","body":[{"type":"Container","style":"warning","items":[{"type":"TextBlock","text":"Esteira falhou: pedidos-api","weight":"Bolder","size":"Medium"},
		{"type":"TextBlock","text":"2 testes quebraram em [regras de desconto](https://contoso.example/testes)"},{"type":"FactSet","facts":[{"title":"Ramo","value":"main"},{"title":"Autoria","value":"Bruno Amostra"}]}]}],
		"actions":[{"type":"Action.OpenUrl","title":"Ver execução","url":"https://contoso.example/run"}]}`))
	raw(c, mri(bruno), 50*time.Minute, "RichText/Html", "<p>Já vi, corrijo em seguida</p>", map[string]any{
		"files": `[{"id":"1","fileName":"analise-latencia.xlsx","fileType":"xlsx","objectUrl":"https://contoso.example/analise-latencia.xlsx"}]`})
	raw(c, mri(diego), 45*time.Minute, "RichText/Html", `<p>Isso ajuda: <a href="https://contoso.example/guia">https://contoso.example/guia</a></p>`, map[string]any{
		"pinned": `{"creatorId":"","pinnedTime":` + strconv.FormatInt(now.UnixMilli(), 10) + `}`,
		"links":  `[{"url":"https://contoso.example/guia","preview":{"title":"Guia de latência","description":"Como achar a consulta lenta em cinco passos"}}]`})
	raw(dm(elisa), mri(elisa), 49*h, "RichText/Html", "", map[string]any{
		"files": `[{"id":"2","fileName":"audio_message_0m12s.m4a","fileType":"m4a","objectUrl":"https://contoso-my.sharepoint.com/personal/elisa/Documents/audio_message_0m12s.m4a"},
			{"id":"3","fileName":"Entrevista com cliente.mp3","fileType":"mp3","objectUrl":"https://contoso-my.sharepoint.com/personal/elisa/Documents/Entrevista.mp3"}]`})
	const object = "https://eu-api.asm.skype.com/v1/objects/0-amostra-"
	raw(dm(elisa), mri(elisa), 48*h, "RichText/Html", `<p>Gravei a tela nova</p><video src="`+object+`clipe/views/video" itemscope="" itemtype="`+clipType+`" data-duration="PT42S" width="1280" height="720">Video-Clip</video>`, nil)
	raw(dm(elisa), mri(elisa), 47*h, "RichText/Html", "", card(audioCard, `{"duration":"PT9S","media":[{"url":"`+object+`voz/views/audio"}]}`))
	raw(thread(engDeploy), mri(diego), 2*h, "RichText/Html", `<h2>Tempo de resposta</h2><p>Antes e depois da 2.14.1:</p><table><tr><td><strong>Rota</strong></td><td><strong>Antes</strong></td><td><strong>Depois</strong></td></tr><tr><td>/busca</td><td>2,8 s</td><td>340 ms</td></tr><tr><td>/pedidos</td><td>900 ms</td><td>210 ms</td></tr></table><hr><p>Medido por 30 minutos.</p>`, nil)
	raw(thread(venRegras), mri(carla), 20*h, "RichText/Html", "<p>Vale a partir de segunda, em todas as lojas.</p>", map[string]any{"title": "Nova regra de cupom", "subject": "O que muda na troca",
		"cards": `[{"contentType":"` + bannerCard + `","content":"{\"colorTheme\":\"blue\"}"}]`})
	year, month, today := now.Local().Date()
	meets := time.Date(year, month, today+1, 14, 0, 0, 0, time.Local).UTC()
	raw(thread(venGeral), mri(carla), 6*h, "RichText/Html", "<div>Fechamento da semana</div>", map[string]any{"meeting": `{"@type":"http://schema.skype.com/ScheduledMeetingCreated","meetingtitle":"Fechamento da semana","organizerId":"` + mri(carla) + `",
		"meetingJoinUrl":"https://teams.microsoft.com/l/meetup-join/19%3afechamento%40thread.tacv2/1","location":"Sala 2","scheduledmeetinginfo":{"startTime":"` + meets.Format(time.RFC3339) + `","endTime":"` + meets.Add(30*time.Minute).Format(time.RFC3339) + `","eventType":"RecurringMaster","eventRecurrencePattern":{"patternType":"Weekly"}}}`})
	raw(thread(venGeral), mri(carla), 5*h, "RichText/Html", `<p>Olá, time!</p><p>Segue a proposta para o <b>segundo semestre</b>, com os preços revistos:</p><ul><li>Plano básico: sem mudança</li><li>Plano completo: 8% a menos</li></ul><p>Podemos conversar na quinta?</p><p>Abraços,<br>Marta</p>`, map[string]any{"subject": "Proposta para o segundo semestre",
		"emaildetails": `{"from":{"name":"Marta Cliente","smtp":"marta@fabrikam.example"},"to":[{"name":"Vendas","smtp":"vendas@contoso.example"}],"cc":[{"name":"Carla Modelo","smtp":"carla@contoso.example"}],"emailLink":"https://contoso.sharepoint.com/sites/vendas/proposta.eml","totalRecipients":2}`})
	raw(dm(bruno), mri(bruno), 20*h, "RichText/Html", `<p>Você viu isto?</p>`+forwardStart+`><p>Vi conexão esgotada no banco, bate com o horário</p></blockquote>`, map[string]any{
		"originalMessageContext": map[string]any{"originalSender": mri(diego), "originalSentTime": now.Add(-85 * time.Minute).UTC().Format(time.RFC3339), "messageId": strconv.FormatInt(now.Add(-85*time.Minute).UnixMilli(), 10), "originalThreadId": thread(engInc)}})
	raw(grupo, mri(ana), 8*h, "ThreadActivity/AddMember", "<addmember><initiator>"+mri(ana)+"</initiator><target>"+mri(elisa)+"</target><target>"+mri(bruno)+"</target></addmember>", nil)
	c = robot
	raw(c, robo, 90*time.Minute, "RichText/Html", "<p>Você entrou no plantão desta semana</p>", nil)
	c = "19:meeting_plan@thread.v2"
	raw(c, mri(ana), 26*h, "ThreadActivity/AddMember", "<addmember><target>"+mri(carla)+"</target></addmember>", nil)
	raw(c, mri(ana), 25*h, "Event/Call", `<ended/><partlist><part identity="a"><duration>2710</duration></part></partlist>`, nil)
	raw(c, mri(ana), 24*h, "RichText/Media_CallRecording", `<URIObject><RecordingStatus status="Success"></RecordingStatus><a href="https://contoso.example/gravacao">Play</a></URIObject>`, nil)
	raw(notesID, mri(eu), 4*h, "RichText/Html", "<p>Lembrar de revisar o PR do Bruno</p>", nil)
	slices.SortStableFunc(t.Messages[grupo], func(a, b Message) int { return strings.Compare(a.ID, b.ID) })
	return t
}
