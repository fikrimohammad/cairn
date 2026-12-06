# The cairn bot GitHub App

The knowledge repo's workflows act as a GitHub App, the "cairn bot": it pushes routing commits to proposal PRs,
comments on them, and later opens, merges and tags promotion PRs. Pushes made with a workflow's own `GITHUB_TOKEN`
don't trigger other workflows, so a routing commit pushed that way would never be validated; an App's pushes are.

## Create it

1. GitHub → Settings → Developer settings → **GitHub Apps → New GitHub App**.
2. **Name:** unique on GitHub, e.g. `cairn-bot-<owner>`. **Homepage URL:** the knowledge repo's URL.
3. **Webhook:** untick *Active*.
4. **Repository permissions:** Contents *Read and write*, Pull requests *Read and write*, Issues *Read-only*.
   Metadata *Read-only* is added automatically. Nothing else.
5. **Where can this GitHub App be installed?** *Only on this account.* Create it.
6. Note the **App ID**, then **Generate a private key** (a `.pem` file downloads).
7. **Install App** → *Only select repositories* → the knowledge repo.

Keep the key out of every repo: store it with mode 600 (for example `~/.config/cairn/cairn-bot.pem`).

## Check it

```sh
CAIRN_BOT_APP_ID=<app id> CAIRN_BOT_KEY_FILE=~/.config/cairn/cairn-bot.pem \
  cairn bot check --repo <owner>/<knowledge repo>
```

It prints `PASS app <id> is installed on <repo>` and when the installation token expires; it never prints a token.

## Use it in the knowledge repo's workflows

```sh
gh secret set CAIRN_BOT_APP_ID --body <app id> -R <owner>/<knowledge repo>
gh secret set CAIRN_BOT_KEY -R <owner>/<knowledge repo> < ~/.config/cairn/cairn-bot.pem
```
