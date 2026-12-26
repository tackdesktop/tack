<div align="center"><img src="assets/tackicon/tack-512.png" width="96" alt=""><h1>Tack</h1></div>

[English](README.md) · **Português**

O Microsoft Teams num app nativo e rápido, com a cara do Slack. Escrito em Go, em cima do [Clack](https://github.com/some-du6e/clack).

<picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/tack-dark.png"><img src="docs/screenshots/tack-light.png" alt="O Tack mostrando uma empresa inventada"></picture>

> Não oficial. Sem ligação com Microsoft, Slack ou Salesforce, donas das próprias marcas. O Tack usa os mesmos serviços internos do Teams web, com a sua conta; a Microsoft não dá suporte a isso e pode mudá-los a qualquer momento. Em conta de trabalho, fale antes com a TI ou a segurança.

## O que funciona

Canais, chats, threads, reações, busca, imagens e arquivos, cartões de app, presença, não lidas, notificações e ligação por voz dentro do app. Seu calendário, com as reuniões abrindo numa janela do Teams web. Seus workspaces de Slack de verdade podem ficar ao lado do Teams, no mesmo app. [A lista completa e o que falta](docs/FEATURES.md) · [Roadmap](docs/ROADMAP.md) (em inglês).

## Instalar

Num Mac, com Chrome, Edge ou Brave ([mais no site](https://rabahzeineddine.github.io/tack/)):

```bash
curl -fsSL https://github.com/RabahZeineddine/tack/releases/latest/download/install.sh | bash
```

Ele vai para `~/Applications` e se atualiza sozinho. Para compilar, com Go:

```bash
packaging/macos/build-tack.sh 0.0.0
open dist/arm64/Tack.app            # dist/amd64 em Mac Intel
```

Para conhecer numa empresa inventada, sem conta e sem conexão:

```bash
go run ./cmd/clack teams --demo
```

## Seus dados

O login é na página da própria Microsoft, num perfil de navegador só do Tack. O token fica nesse navegador: o Tack pede que a página faça cada requisição. Não há servidor nosso no meio. O Tack pergunta uma vez se pode avisar quem o desenvolve sobre quebras e tempo de abertura, nunca mensagens, nomes ou links; até você aceitar, não envia nada. As últimas 100 mensagens das conversas que você abriu nos últimos 30 dias ficam no seu computador para aparecer na hora, criptografadas com uma chave guardada no Keychain do macOS; em Preferências, Avançado, dá para desligar, e isso apaga tudo. O resto do cache é apagado ao abrir e ao fechar; ficam os nomes e os rascunhos não enviados. [Como funciona](docs/TEAMS.md).

## Contribuir

Problemas, ideias e pull requests são bem-vindos, em português ou inglês: comece pelo [CONTRIBUTING.md](CONTRIBUTING.md). Falha de segurança vai pelo [SECURITY.md](SECURITY.md).

## Créditos

O [Clack](https://github.com/some-du6e/clack) (MIT) é a interface e a maior parte deste código; o [README dele](docs/clack/README.md) continua aqui. O [Rusty Teams](https://github.com/danieldaeschle/rusty-teams) (MIT) mostrou como os serviços do Teams funcionam. O resto está em [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Licença MIT.
