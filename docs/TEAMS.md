# Tack (modo Teams)

O Clack com o Microsoft Teams no lugar do Slack. É um app só: a ponte com o
Teams roda no mesmo processo da interface. "Tack" é nome de trabalho e está em
`teamsName` (cmd/clack/teams.go), no Info-Tack.plist e em packaging/release.

    clack teams                 abre no seu Teams
    clack teams --read-only     nunca muda nada no Teams
    clack teams --demo          empresa inventada, sem login e sem conexão
    clack teams --claude        já abre com a conversa com o Claude (também em Preferências › Tack)
    clack teams --update        instala a versão nova sem abrir a janela

## Versões

    packaging/macos/build-tack.sh 0.2.0                       gera o Tack.app
    DRY=1 packaging/release/release.sh 0.2.0                  prepara a versão
    packaging/release/release.sh 0.2.0                        publica

Cada versão sai nas releases do repositório. O app confere `SHA256SUMS` e a
assinatura ed25519 dele (`SHA256SUMS.sig`) antes de trocar de versão. A chave privada fica no keychain de quem publica, no
item `tack-release-2`, que nenhum programa lê sem a pessoa permitir na tela: sem ela, nenhum app instalado aceita outra versão.
A 0.7.19 foi a última assinada pela chave antiga (`tack-release`) e a primeira a aceitar as duas. Quem está numa versão
anterior precisa passar por ela, ou baixar a nova na página de versões.

## Como funciona

    interface do Clack
      │ API do Slack, em 127.0.0.1, num endereço secreto por execução
    internal/teams (ponte)
      │ comandos por pipe, sem porta aberta
    Chrome, Edge ou Brave, com perfil próprio, numa página do Teams já logada
      │ https, com o token da própria página
    serviços do Teams

Esse navegador roda sem janela (`--headless=new`). Só o login precisa de uma:
`Browser.withWindows` abre o navegador de novo com janela, e ele fica assim,
minimizado, até o Tack reabrir. Fechar logo depois do login acabaria com a
sessão de quem não pediu para continuar conectado. Se a empresa proíbe navegador
sem janela, ou não aceita a sessão dele (`Browser.wantsWindow`), ele também volta
a ter uma (`Browser.refused`). Link clicado em outro
app pode cair nele, porque o sistema não o distingue do navegador da pessoa:
`browser_links.go` passa adiante.

O login é o da Microsoft, na janela do navegador. O token não sai da página:
a ponte pede que ela faça a requisição e recebe só a resposta. O processo do
app só fala com a internet para o som das ligações, a consulta de versão nova e,
se houver um workspace de Slack, o Slack (`tlsfp.Allow`). O resto é barrado.

## Legendas e transcrição das ligações

Com as legendas ligadas (menu ⋯ da ligação), o som vai para o `tack-listen`
(`native/listen`), um processo à parte que usa a transcrição do próprio macOS 26:
nada sai do computador. Dois canais separam a sua voz da dos outros. Quando a
ligação acaba, `internal/teams/transcripts.go` guarda o texto cifrado em `calls/`
e mostra na conversa "Ligações". O `--claude` e outros agentes leem por
`list_calls` e `read_call`.

De reunião gravada, quem transcreve é o próprio Teams. O botão na mensagem da
gravação (`internal/teams/recordings.go`) lê esse texto no SharePoint da
organização, com o acesso da pessoa, e o guarda junto das ligações.

## Foto, vídeo e documento anexados

O Teams guarda o anexo no SharePoint e manda só o link. `internal/teams/inline.go`
o põe na conversa como arquivo do Slack: foto e vídeo aparecem ali, e o vídeo
toca lendo só as partes de que precisa. Dimensões, duração, miniatura e o
endereço do conteúdo vêm de uma consulta só (`driveItem`), feita quando o arquivo
aparece na tela. Esse endereço dispensa login, vale cerca de uma hora e fica só na
memória. Quem não tem acesso ao arquivo vê o cartão de sempre, que abre no
navegador.

`core.App.Stored` é por onde o tocador e o gerenciador de downloads leem esses
arquivos. Nos espaços do Slack ele não existe.

## Prévia de link

No Teams quem faz a prévia é quem manda a mensagem, e ela vai na propriedade
`links`. `internal/teams/linkpreview.go` pede título, descrição e imagem ao
serviço de prévias do próprio Teams (`/urlp/v1/url/info`, no mesmo endereço das
imagens) assim que o rascunho tem um link, e a mensagem espera no máximo 1,5 s
por isso. Vai uma por mensagem, a do primeiro link, como o Teams mostra. Ao
editar, a prévia fica enquanto o link estiver no texto. Tirar a prévia edita a
mensagem.

## Slack ao lado do Teams

O Teams é uma conta a mais do Clack (`cmd/clack/tack.go`): refeita a cada
abertura, nunca gravada. As contas de Slack são as do próprio Clack, com troca,
conexão em segundo plano e notificação. O link de login do Slack (`slack://`) é
do app que já o tinha; o Tack o pega só durante o login e devolve
(`desktop.SchemeLoan`).

## Tempo real e ligações

A página mantém o socket do Teams (Trouter), com um registro para mensagens e
outro para chamadas. Sem ele, a ponte volta a consultar a cada poucos segundos.

Ligação em conversa direta ou em grupo toca e acontece no app, por voz
(`line.go`, `huddle/line.go`): a página leva a sinalização, e o som vai direto
deste processo (WebRTC, Opus) para a outra pessoa ou para os servidores do Teams.
Reunião abre no Teams web, no navegador da pessoa, com câmera e tela.

Com uma pessoa, câmera e tela são duas linhas da própria conexão, e ligar ou
desligar troca as descrições (`huddle/line_video.go`). Em grupo, quem distribui o
vídeo é o servidor do Teams (`seats.go`, `huddle/line_mixer.go`): a oferta já leva
a linha da câmera, a da tela e nove lugares, cada um para a câmera de alguém. A
lista de participantes diz o número de cada câmera, e a ponte pede ao servidor
qual vem em cada lugar, menor quando há muita gente. Com mais câmeras que lugares,
fica quem falou por último. Ligar a nossa câmera é só um aviso, sem nova descrição.

## O que passa

`allowed`, `allowedMedia` (leitura) e `allowedWrite` (escrita) listam os únicos
endereços que a ponte aceita. Escrita é: mensagem, resposta, edição e exclusão
da própria mensagem, reação, imagem, documento, chat novo, fixar e marca de
leitura. `allowedCall` libera só o serviço de chamadas. Nada é repetido
sozinho: uma mensagem cuja resposta se perdeu pode ter chegado.

## De um lado para o outro

| Teams | Aqui |
|---|---|
| Time | seção na barra lateral |
| Seção criada por você, favoritos | seção, com estrela |
| Canal | canal (nome repetido ganha o do time) |
| Post e respostas | thread |
| Resposta num chat | citação, porque chat do Teams não tem thread |
| Chat 1:1 e em grupo | DM e DM em grupo |
| Chat de reunião | seção Reuniões |
| Cartão de app, alarme | anexo com barra colorida |
| Documento | cartão que abre no navegador |

O Teams marca como `hidden` todo chat 1:1. Isso não quer dizer oculto.

## O que ainda não faz

A lista completa está em [FEATURES.md](FEATURES.md).

- Reunião dentro do app: abre no Teams web, com câmera e tela.
- Criar canal. Canal novo só aparece ao reabrir. Chat novo aparece sozinho.
- Notificação do macOS: o sistema recusa (`UNErrorDomain 1`) no app assinado sem
  certificado, no macOS 27. Falta testar com Developer ID.
- Edição de mensagem com arquivo, imagem ou título é recusada, porque perderia
  essas partes.
- Windows: falta o pipe do navegador e a busca do executável.

## No disco

`~/Library/Application Support/Tack` (só o seu usuário lê): perfil do
navegador, preferências, itens salvos, rascunhos não enviados, um log sem
conteúdo de mensagem e `list.json`, a lista de times, canais, chats e pessoas
que deixa a janela abrir na hora. Ela só tem nomes, nunca mensagem.

`messages/` guarda as últimas 100 mensagens de cada conversa aberta nos últimos
30 dias, para ela aparecer antes de o Teams responder. Os arquivos são
criptografados (AES-GCM) com uma chave que fica no Keychain do macOS, e o nome
deles não diz qual é a conversa. Assim que o Teams responde, o Tack confere o que
mostrou: traz o que mudou e tira o que foi apagado. Dá para desligar em
Preferências, Avançado, e isso apaga tudo. Entrar com outra conta também apaga.
Sem Keychain (Windows e Linux, por enquanto), nada é guardado.

O resto do cache, de mensagens e imagens, é apagado ao abrir e ao fechar.

## Numa conta de trabalho

O Tack usa APIs internas do Teams, sem suporte da Microsoft, com a conta da
pessoa: fale antes com a TI ou a segurança da empresa. Sem assinatura Developer
ID e notarização, o macOS pode mostrar alerta ao instalar.
