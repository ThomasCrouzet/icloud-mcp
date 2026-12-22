# Serveur MCP iCloud pour agents IA : calendrier, contacts et mail

ThomasCrouzet/icloud-mcp connecte un agent IA au calendrier, aux contacts et au mail iCloud, sur macOS et Linux. Programme local, en lecture seule par défaut.

Cette page résume le projet en français. Elle correspond à la version 1.14.0.
Le reste de la documentation est en anglais.

## Ce que c'est

`icloud-mcp` est un serveur MCP (Model Context Protocol) pour un compte iCloud.
Votre hôte MCP, par exemple Hermes Agent, Claude Code ou Claude Desktop, le
lance comme un programme local et lui parle par l'entrée et la sortie
standard (stdio). Le serveur appelle iCloud avec un mot de passe pour app
(app-specific password), jamais avec le mot de passe principal du compte
Apple.

| Domaine | Protocole | Plateformes |
|---|---|---|
| Calendrier | CalDAV | macOS, Linux |
| Contacts | CardDAV | macOS, Linux |
| Mail | IMAP et SMTP | macOS, Linux |
| Rappels | EventKit, par l'application auxiliaire macOS | macOS 14 ou plus récent |
| iCloud Drive | Dossier iCloud Drive, par l'application auxiliaire macOS | macOS 14 ou plus récent |
| Photos | PhotoKit, par l'application auxiliaire macOS | macOS 14 ou plus récent |

Plusieurs dépôts GitHub portent le nom `icloud-mcp`. Cette documentation
décrit [ThomasCrouzet/icloud-mcp](https://github.com/ThomasCrouzet/icloud-mcp).

## Pourquoi ce serveur

- **Un seul binaire Go.** Il n'y a pas de Node.js ni de Python à installer.
- **Linux sans Mac.** Le calendrier, les contacts et le mail fonctionnent de
  la même façon sur un serveur Linux et sur un Mac.
- **Lecture seule par défaut.** Le premier lancement ne peut rien modifier.
- **Une application auxiliaire signée.** Sur un Mac, les rappels, iCloud Drive
  et Photos passent par `IcloudMcpHelper.app`, signée avec un certificat Developer ID et notarisée par Apple.
  Le serveur n'automatise aucune interface et n'utilise aucune API privée.
- **Des versions vérifiables.** Chaque fichier d'une version a une somme
  SHA-256 et une signature cosign.
- **Aucune télémétrie.** Le serveur contacte seulement des hôtes iCloud fixes.

## Démarrage rapide

Il faut un compte Apple avec l'authentification à deux facteurs et un mot de
passe pour app. Sur un Mac :

```sh
brew install --cask thomascrouzet/tap/icloud-mcp
icloud-mcp setup --host claude-code --write
```

Sur Linux, à partir de la version qui suit la v1.14.0, la même commande
`brew install` installe le binaire seul avec Homebrew sur Linux (`amd64` et
`arm64`), sans l'app d'aide. Sinon, téléchargez l'archive de la
[dernière version](https://github.com/ThomasCrouzet/icloud-mcp/releases/latest),
puis lancez `icloud-mcp setup` avec le nom de votre hôte, par exemple
`--host hermes`.

La commande `setup` demande l'adresse du compte et le mot de passe pour app,
vérifie l'accès, puis range le mot de passe dans le trousseau macOS, dans le
Secret Service de Linux ou dans un fichier en mode 0600. Elle affiche ensuite
le bloc de configuration de votre hôte. Ce bloc ne contient aucun secret.

La commande `setup` demande aussi l'adresse iCloud Mail. Appuyez sur Entrée si
c'est l'adresse du compte Apple. Donnez une autre adresse si elle est
différente. Répondez `none` si le compte n'a pas d'adresse iCloud Mail : le
mail reste alors désactivé.

Redémarrez ensuite votre hôte et demandez : "Call `icloud_capabilities`, then
`list_calendars`." La réponse doit indiquer `readOnly` à true et 14 outils, ou
19 outils si vous avez confirmé une adresse iCloud Mail.

Sur un Mac, les préréglages `assistant` et `full` activent les rappels, iCloud
Drive et Photos. Chaque domaine demande une autorisation de macOS. Donnez-la
une fois, sur le Mac, dans votre session :

```sh
icloud-mcp helper authorize
icloud-mcp helper status
```

La commande `helper status` affiche chaque autorisation et ne demande rien.

Pour vérifier la connexion, lancez `icloud-mcp -doctor`. Cette commande lit
seulement. Elle ne crée, ne modifie et n'envoie rien.

Les guides détaillés sont en anglais : [démarrage rapide](quickstart.md),
[Hermes Agent](quickstart/hermes.md), [Claude Code](quickstart/claude-code.md)
et [guide de la commande setup](setup.md).

## Permissions

Le réglage par défaut lit le calendrier et les contacts et ne modifie rien.
Chaque type de modification demande une permission nommée, par exemple
`calendar.write` pour créer un événement ou `mail.send` pour envoyer un
message. Un outil sans sa permission n'existe pas pour l'hôte : le modèle ne
peut donc pas l'appeler. L'envoi de mail demande en plus une liste exacte de
destinataires autorisés. La variable `ICLOUD_MCP_READ_ONLY=true` retire tous
les outils de modification et d'envoi, quelle que soit la liste des
permissions. Les détails sont dans les
[préréglages](setup.md#presets) et la page [sécurité](security.md).

## Limites

- Les rappels, iCloud Drive et Photos demandent un Mac. Ils ne fonctionnent
  pas sur Linux.
- Certains services Apple, par exemple Notes et Localiser, ne sont pas pris
  en charge. La [liste des services exclus](faq.md#which-apple-services-are-out-of-scope)
  les nomme tous (en anglais).
- Windows et les Mac à processeur Intel n'ont pas de version publiée.

## Pour aller plus loin

- [Questions fréquentes](faq.md) (en anglais)
- [Politique de confidentialité](privacy.md) (en anglais) : les résultats vont à
  votre application d'IA et à son modèle
- [Code source et versions](https://github.com/ThomasCrouzet/icloud-mcp)

ThomasCrouzet/icloud-mcp est un projet indépendant sous licence MIT. Il n'est
ni affilié à Apple ni approuvé par Apple. iCloud et iCloud Drive sont des
marques de service d'Apple Inc., déposées aux États-Unis et dans d'autres pays
et régions.
