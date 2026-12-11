# Trilhas · Udemy (extensão do Chrome)

Marca no Trilhas os passos das aulas que você conclui na Udemy. Ela roda só
no player do curso (`udemy.com/course/…/learn/…`), lê o currículo e o seu
progresso pela mesma API que o player usa, já logada como você, e envia ao
Trilhas só os ids, os títulos das aulas e o que está concluído. Sua sessão da
Udemy não sai da Udemy, e a extensão não pede senha.

## Quando ela sincroniza

- Ao abrir uma aula do curso.
- Quando o player passa para outra aula (a Udemy marca o vídeo como concluído
  quando ele termina).
- Quando você marca ou desmarca uma aula na lista lateral.
- Quando você volta para a aba, ou pelo botão **Sincronizar agora** no ícone
  da extensão.

## Instalar

1. No servidor, gere um token e coloque em `SYNC_TOKEN` no `.env`:
   `openssl rand -hex 32`. Depois `docker compose up -d --build`.
2. No Chrome, abra `chrome://extensions`, ligue o **Modo do desenvolvedor** e
   clique em **Carregar sem compactação**. Escolha a pasta
   `extensions/udemy-sync` do repositório.
3. Abra as opções da extensão (ícone da extensão › Opções), preencha o
   endereço do Trilhas (o mesmo do navegador, por exemplo
   `https://trilhas.SEU-TAILNET.ts.net:8443`) e o token, e clique em
   **Salvar**. O Chrome pede permissão para esse endereço: aceite. Depois,
   **Testar conexão**.
4. Abra uma aula do curso na Udemy. Em alguns segundos aparece um aviso no
   canto da página com o que mudou no Trilhas.

O computador precisa estar na tailnet para alcançar o Trilhas.

## Como ela acha a trilha e os passos

A trilha é a que tem o link da página do curso como material de um passo.
Cada passo lista as aulas que cobre embaixo de **Aulas na Udemy** na
descrição. Uma aula que nenhum passo lista vira um passo novo no módulo da
seção dela. Detalhes no README principal, em "Udemy sync".

## Marcar também na Udemy (opcional)

Nas opções, "Quando eu concluir um passo no Trilhas, marcar as aulas dele
como concluídas na Udemy". Com isso ligado, na próxima sincronização a
extensão marca na Udemy as aulas dos passos que você concluiu no Trilhas.
Vem desligado.

## Se der erro

- **token inválido**: o token das opções não é o `SYNC_TOKEN` do servidor.
- **nenhuma trilha tem o link desse curso**: adicione o link do curso como
  material de um passo da trilha.
- **a Udemy respondeu 401/403**: recarregue a página da Udemy (a sessão pode
  ter expirado).

## Testes

`node --test extensions/udemy-sync/lib.test.js` testa as funções puras de `lib.js`.
