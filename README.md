# Omnitalon

**Find the best local language model for your PC and your need, from measures made on your PC.**

[Version française plus bas](#omnitalon-en-français)

![The answer of Omnitalon](docs/images/answer-en.png)

Tools that recommend a model work from specifications and published scores. Omnitalon downloads a few candidates, asks them the same questions on *your* PC, times them, tries their settings, and gives one answer: this model, with these settings, this fast, this often right, with its margin of error. Then it launches it.

You need no knowledge of engines, quantization or command lines. Every figure and every setting is one click away for those who want them.

> The pictures come from `omnitalon --demo`: the PC, the models and the figures in them are invented.

## State of the beta

What has been tried for real with the versions up to 0.1.0-beta.5, and what has not:

| | State |
|---|---|
| Windows 11 26H2, without a graphics card (virtual machine) | **Verified**: installer, interface in Edge, a trial killed in the middle and resumed, an Express trial to its answer, launch of the model and its chat page |
| Linux with an NVIDIA RTX 2070 SUPER (PC, in a container) | **Verified**: two whole Full trials of three models each, chat and code, with CUDA, on the card and spilling into system memory |
| Linux, without a graphics card (container) | **Verified**: download, trial killed in the middle and resumed, answer, launch, chat, stop, uninstall; interface in Chromium |
| Windows with a graphics card | **Not verified** |
| AMD and Intel cards, integrated graphics | **Not verified**: the reading of their memory comes from the documentation of the systems |
| Windows 10 | **Not verified** |
| Firefox | **Not verified** |
| Exports to Ollama and LM Studio | **Not verified**: the texts come from their documentation |
| Mac with an Apple chip (M1 or later) | **Partly verified**: installed and opened on a real Mac (M5 Pro, macOS 27.3); trials only on the machines of GitHub, without the graphics chip |
| Mac with an Intel chip | **Not supported** |

If one of the lines that are not verified is your PC, your report is worth a lot: see [Give feedback](#give-feedback).

## What it does

1. **Your PC.** Reads the graphics card, the memory, the disk and the programs that use the card.
2. **Your need.** Four questions: the use (chat, documents, code, tools, reasoning), the length of your texts, what matters most, and whether the PC is shared meanwhile. A shared PC leaves memory to its other programs: 2 GB of a graphics card, an eighth of the memory of a Mac (2 GB at least), a quarter of the memory of a PC without a card. You can change this amount.
3. **The plan.** Models that fit, with the reason of each choice, its size and the time it will take. Remove one, or add a GGUF file you already have.
4. **The trials.** They can be stopped and resumed. When the program is killed in the middle, the measures already made stay.
5. **Your answer.** Launch the model and chat, create a shortcut, copy the command, use its OpenAI-compatible address, or export it to Ollama or LM Studio.

| Formula | Content | Expected time with a graphics card, downloads excluded |
|---|---|---|
| Express | one model, or the next ones if it does not suit: speed, settings, and 12 questions that give a rough idea of the quality | about 25 min |
| Full | up to three models, their speed and quality, the settings of the best one. A model too long for this hour gives way to a quicker one | about 1 h, more on a slow PC |
| Night | up to six models, more precise measures | several hours |

These times are estimates. The plan computes them again for your PC, and the trial corrects them with its measures.

![The plan](docs/images/plan-en.png)
![A trial in progress](docs/images/trials-en.png)

## Install

Downloads are on the [releases page](https://github.com/Omniatek-fr/omnitalon/releases), with their checksums.

- **Windows 11 (x64).** Run the installer. It needs no administrator rights. The program is not signed: Windows shows a warning. Compare the checksum of the file with `SHA256SUMS`, then choose *More info*, *Run anyway*. The zip archive needs no installation: open `omnitalonw.exe`.
  - **If Smart App Control is on** (Windows Security, App & browser control), Windows blocks unsigned programs without a way around it. It decides file by file. On our test machine it blocked the installer, `omnitalonw.exe` and the `omnitalon.exe` of version 0.1.0-beta.3, although it had accepted earlier builds of the same program. You can try `omnitalon.exe` from the zip archive; if it stays blocked, this beta cannot run on that PC. Do not turn the protection off for Omnitalon: some versions of Windows cannot turn it on again.
- **Linux (x64, glibc 2.34 or later).** Unpack the archive and run `./install.sh`, as your own user.
- **Mac with an Apple chip (M1 or later, macOS 13.3 or later).** See [On a Mac](#on-a-mac).

To look around without downloading any model: `omnitalon --demo`.

Models take several gigabytes each. To keep them on another disk, open *Settings*, *Models folder*, and choose the folder with *Browse*: its free space is shown before you save. An external disk works as long as it is plugged in. On Linux, the *Browse* button needs `zenity` or `kdialog`; without them, type the path. On a Mac, macOS may ask whether Omnitalon can access the disk.

Uninstalling asks whether to keep the downloaded models. Files that Omnitalon did not create are never deleted.

### On a Mac

The program is free of charge and has no paid Apple signature. macOS blocks such a program when a browser downloaded it, and lets it run when the Terminal did: the first way is the shortest.

**With the Terminal.** Open *Terminal* (press Command and Space, type `Terminal`, press Return), paste this line and press Return:

```sh
(cd "$(mktemp -d)" && curl -fL https://github.com/Omniatek-fr/omnitalon/releases/download/v0.1.0-beta.5/omnitalon-0.1.0-beta.5-macos-arm64.tar.gz | tar xzf - && ./omnitalon-*/install.sh && open ~/Applications/Omnitalon.app)
```

It downloads the archive, checks its files, copies Omnitalon into the *Applications* folder of your account and opens it in your browser. No password is asked. Next time, open Omnitalon with Spotlight (Command and Space, then `Omnitalon`). The same line, taken from the page of a later version, updates it.

**With the Finder**, on macOS 15 and later:

1. Download `omnitalon-<version>-macos-arm64.tar.gz` from the [releases page](https://github.com/Omniatek-fr/omnitalon/releases) and double-click it in *Downloads*. A folder appears.
2. Drag *Omnitalon* from this folder to *Applications*, before you open it.
3. Open it. macOS says that it cannot check it: choose *Done*, not *Move to Trash*.
4. Open *System Settings*, *Privacy & Security*, and scroll down to *Security*. Next to the line about Omnitalon, choose *Open Anyway*. This button stays about one hour after step 3.
5. Confirm with *Open Anyway* and your password. macOS does not ask again.

Omnitalon has no window and no icon in the Dock: it is a page of your browser. *Settings*, *Stop Omnitalon* stops it; it also stops by itself after ten minutes without use.

**Send the diagnostic file.** If something fails, or to say that everything works: in Omnitalon, open *Settings*, then *Diagnostic file*. You see the text, and you save it as a file to send. If the page does not open, paste this in the Terminal: it writes the file in *Downloads*.

```sh
~/.local/bin/omnitalon report
```

After an installation with the Finder, the command is `/Applications/Omnitalon.app/Contents/MacOS/omnitalon report`.

**Uninstall.** Paste this in the Terminal. It asks whether to keep the models:

```sh
sh ~/Applications/Omnitalon.app/Contents/Resources/uninstall.sh
```

After an installation with the Finder, remove the `~` at the beginning of the path. The application in the Trash alone would leave its data and its models on the disk.

## What it contacts

Omnitalon has no account, no telemetry and no server. It listens on 127.0.0.1 only. It downloads from these addresses, and sends them nothing about you:

| Address | For |
|---|---|
| `github.com`, `release-assets.githubusercontent.com` | llama.cpp |
| `huggingface.co`, `*.hf.co` | the models |
| `files.pythonhosted.org` | on Windows, the Microsoft Visual C++ libraries when they are missing |

Every download is checked against a digest written in the program. Once the engine and the models are there, a trial or a chat downloads nothing.

Code written by the models under test runs in WebAssembly, in a separate process, without access to your files or to the network.

## Limits

- The questions measure conversation, instructions, summaries, languages, extraction, long documents, code, tools, reasoning and general knowledge, in French or in English. They do not measure creative writing, role play or images.
- With 60 questions, the margin is about 9 points around 85 %. Two models within the margin are shown as tied.
- Close games and videos during a trial: another program that uses the card changes the measures.
- One engine for now, llama.cpp. It has no version for Macs with an Intel chip.

## Give feedback

When something fails, *Diagnostic file*, on the screen of the failure and in the settings, shows you a text file that describes your PC, the last trials and what failed, without your name, the name of your PC or your folders, and without your chats. Save it, read it, then send it to the person who told you about Omnitalon, or attach it to an issue on GitHub. If the interface does not open, `omnitalon report` writes the same file in your Downloads folder.

*Share my results* and *Report on GitHub* show you a text, without your name, the name of your PC or your folders. You can edit it. It leaves your PC only if you copy it or open the GitHub form, which receives it already filled in; it becomes public when you submit the form. `omnitalon diag` prints what the program reads of your cards: it helps when a card is not recognized.

## Build from source

Go 1.27.5, Node 22.18 or later, and [uv](https://docs.astral.sh/uv/) (it runs the script that compiles a part of the Python library).

```sh
go run ./tools/assets                          # CPython for WebAssembly, checked by digest
(cd web && npm ci && npm run build)            # the interface, copied into internal/server/dist
CGO_ENABLED=0 go build ./cmd/omnitalon
```

`tools/build.sh <version>` builds the archives of a release, and the Windows installer when Inno Setup is there. See [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/architecture.md](docs/architecture.md).

## Credits

- [llama.cpp](https://github.com/ggml-org/llama.cpp) runs the models.
- Ignis, whose scoring and statistics rules are used here.
- [wazero](https://github.com/tetratelabs/wazero), [CPython](https://www.python.org/), [SQLite](https://sqlite.org/) with [go-sqlite3](https://github.com/ncruces/go-sqlite3), [React](https://react.dev/), [Apache ECharts](https://echarts.apache.org/) and [Archivo](https://github.com/Omnibus-Type/Archivo).
- The people who publish open models.

All components and their licenses: [THIRD_PARTY.md](THIRD_PARTY.md). Omnitalon is under the [MIT license](LICENSE); each model has its own, which the plan shows when it has conditions.

---

# Omnitalon en français

**Trouve le meilleur modèle de langage local pour ton PC et ton besoin, à partir de mesures.**

[English version above](#omnitalon)

![La réponse d'Omnitalon](docs/images/answer-fr.png)

Les outils qui conseillent un modèle partent de fiches techniques et de notes publiées. Omnitalon télécharge quelques candidats, leur pose les mêmes questions sur *ton* PC, les chronomètre, essaie leurs réglages, et donne une réponse : ce modèle, avec ces réglages, cette vitesse, cette part de bonnes réponses et sa marge d'erreur. Ensuite il le lance.

Aucune connaissance des moteurs, de la compression ou des lignes de commande n'est nécessaire. Chaque chiffre et chaque réglage est à un clic pour ceux qui les veulent.

> Les images viennent de `omnitalon --demo` : le PC, les modèles et les chiffres y sont inventés.

## État de la bêta

Voici ce qui a été essayé pour de vrai avec les versions jusqu'à 0.1.0-beta.5, et ce qui ne l'est pas :

| | État |
|---|---|
| Windows 11 26H2, sans carte graphique (machine virtuelle) | **Vérifié** : installeur, interface dans Edge, essai tué en plein milieu puis repris, essai Express jusqu'à sa réponse, lancement du modèle et sa page de discussion |
| Linux avec une NVIDIA RTX 2070 SUPER (PC, dans un conteneur) | **Vérifié** : deux essais Complet entiers de trois modèles chacun, discussion et code, avec CUDA, sur la carte et en débordant dans la mémoire vive |
| Linux, sans carte graphique (conteneur) | **Vérifié** : téléchargement, essai tué en plein milieu puis repris, réponse, lancement, discussion, arrêt, désinstallation ; interface dans Chromium |
| Windows avec une carte graphique | **Non vérifié** |
| Cartes AMD et Intel, cartes intégrées | **Non vérifié** : la lecture de leur mémoire vient de la documentation des systèmes |
| Windows 10 | **Non vérifié** |
| Firefox | **Non vérifié** |
| Exports vers Ollama et LM Studio | **Non vérifié** : les textes viennent de leur documentation |
| Mac à puce Apple (M1 ou plus récent) | **Vérifié en partie** : installé et ouvert sur un vrai Mac (M5 Pro, macOS 27.3) ; essais seulement sur les machines de GitHub, sans la puce graphique |
| Mac à puce Intel | **Non géré** |

Si une des lignes non vérifiées est ton PC, ton retour compte beaucoup : voir [Donner ton avis](#donner-ton-avis).

## Ce qu'il fait

1. **Ton PC.** Il lit la carte graphique, la mémoire, le disque et les programmes qui occupent la carte.
2. **Ton besoin.** Quatre questions : l'usage (discuter, documents, code, outils, raisonner), la longueur des textes, ta priorité, et si le PC sert à autre chose pendant ce temps. Un PC partagé laisse de la mémoire à ses autres programmes : 2 Go d'une carte graphique, un huitième de la mémoire d'un Mac (2 Go au moins), un quart de la mémoire d'un PC sans carte. Tu peux changer cette quantité.
3. **Le plan.** Des modèles qui tiennent, avec la raison de chaque choix, sa taille et le temps prévu. Tu peux en retirer un, ou ajouter un fichier GGUF que tu possèdes.
4. **Les essais.** Tu peux les arrêter et les reprendre. Si le programme est tué en plein milieu, les mesures déjà faites restent.
5. **Ta réponse.** Lance le modèle et discute, crée un raccourci, copie la commande, utilise son adresse compatible OpenAI, ou exporte-le vers Ollama ou LM Studio.

| Formule | Contenu | Durée prévue avec une carte graphique, hors téléchargement |
|---|---|---|
| Express | un modèle, ou les suivants s'il ne convient pas : vitesse, réglages, et 12 questions qui donnent une idée de la qualité | environ 25 min |
| Complet | trois modèles au plus, vitesse et qualité, réglages du meilleur. Un modèle trop long pour cette heure cède la place à un plus rapide | environ 1 h, plus sur un PC lent |
| Nuit | six modèles au plus, mesures plus précises | plusieurs heures |

Ces durées sont des estimations. Le plan les recalcule pour ton PC, puis l'essai les corrige avec ses mesures.

![Le plan](docs/images/plan-fr.png)
![Un essai en cours](docs/images/trials-fr.png)

## Installer

Les téléchargements sont sur la [page des versions](https://github.com/Omniatek-fr/omnitalon/releases), avec leurs empreintes.

- **Windows 11 (x64).** Lance l'installeur. Il ne demande pas de droits d'administrateur. Le programme n'est pas signé : Windows affiche un avertissement. Compare l'empreinte du fichier avec `SHA256SUMS`, puis choisis *Informations complémentaires*, *Exécuter quand même*. L'archive zip se passe d'installation : ouvre `omnitalonw.exe`.
  - **Si le Contrôle intelligent des applications est activé** (Sécurité Windows, Contrôle des applications et du navigateur), Windows bloque les programmes non signés, sans moyen de passer outre. Il décide fichier par fichier. Sur notre machine d'essai, il a bloqué l'installeur, `omnitalonw.exe` et le `omnitalon.exe` de la version 0.1.0-beta.3, alors qu'il avait accepté des versions précédentes du même programme. Tu peux essayer `omnitalon.exe` de l'archive zip ; s'il reste bloqué, cette bêta ne peut pas tourner sur ce PC. Ne coupe pas cette protection pour Omnitalon : certaines versions de Windows ne permettent pas de la réactiver.
- **Linux (x64, glibc 2.34 ou plus récente).** Décompresse l'archive et lance `./install.sh`, avec ton propre compte.
- **Mac à puce Apple (M1 ou plus récent, macOS 13.3 ou plus récent).** Voir [Sur un Mac](#sur-un-mac).

Pour visiter sans télécharger de modèle : `omnitalon --demo`.

Chaque modèle pèse plusieurs gigaoctets. Pour les ranger sur un autre disque, ouvre *Réglages*, *Dossier des modèles*, et choisis le dossier avec *Parcourir* : sa place libre s'affiche avant que tu enregistres. Un disque externe convient tant qu'il est branché. Sous Linux, le bouton *Parcourir* a besoin de `zenity` ou de `kdialog` ; sans eux, tape le chemin. Sur un Mac, macOS peut demander si Omnitalon a le droit d'accéder au disque.

La désinstallation demande si les modèles téléchargés restent. Les fichiers qu'Omnitalon n'a pas créés ne sont jamais effacés.

### Sur un Mac

Le programme est gratuit et n'a pas la signature payante d'Apple. macOS bloque un tel programme quand un navigateur l'a téléchargé, et le laisse tourner quand c'est le Terminal : la première voie est la plus courte.

**Avec le Terminal.** Ouvre *Terminal* (touches Commande et Espace, tape `Terminal`, puis Entrée), colle cette ligne et appuie sur Entrée :

```sh
(cd "$(mktemp -d)" && curl -fL https://github.com/Omniatek-fr/omnitalon/releases/download/v0.1.0-beta.5/omnitalon-0.1.0-beta.5-macos-arm64.tar.gz | tar xzf - && ./omnitalon-*/install.sh && open ~/Applications/Omnitalon.app)
```

Elle télécharge l'archive, contrôle ses fichiers, copie Omnitalon dans le dossier *Applications* de ton compte et l'ouvre dans ton navigateur. Aucun mot de passe n'est demandé. Ensuite, ouvre Omnitalon avec Spotlight (Commande et Espace, puis `Omnitalon`). La même ligne, prise sur la page d'une version suivante, le met à jour.

**Avec le Finder**, sous macOS 15 ou plus récent :

1. Télécharge `omnitalon-<version>-macos-arm64.tar.gz` depuis la [page des versions](https://github.com/Omniatek-fr/omnitalon/releases) et double-clique dessus dans *Téléchargements*. Un dossier apparaît.
2. Glisse *Omnitalon* de ce dossier vers *Applications*, avant de l'ouvrir.
3. Ouvre-le. macOS dit qu'il ne peut pas le vérifier : choisis *Terminé*, pas *Placer dans la corbeille*.
4. Ouvre *Réglages Système*, *Confidentialité et sécurité*, et descends jusqu'à *Sécurité*. À côté de la ligne sur Omnitalon, choisis *Ouvrir quand même*. Ce bouton reste environ une heure après l'étape 3.
5. Confirme avec *Ouvrir quand même* et ton mot de passe. macOS ne redemande plus.

Omnitalon n'a ni fenêtre ni icône dans le Dock : c'est une page de ton navigateur. *Réglages*, *Arrêter Omnitalon* l'arrête ; il s'arrête aussi tout seul après dix minutes sans utilisation.

**Envoyer le fichier de diagnostic.** Si quelque chose échoue, ou pour dire que tout marche : dans Omnitalon, ouvre *Réglages*, puis *Fichier de diagnostic*. Tu vois le texte, puis tu l'enregistres dans un fichier à envoyer. Si la page ne s'ouvre pas, colle ceci dans le Terminal : il écrit le fichier dans *Téléchargements*.

```sh
~/.local/bin/omnitalon report
```

Après une installation avec le Finder, la commande est `/Applications/Omnitalon.app/Contents/MacOS/omnitalon report`.

**Désinstaller.** Colle ceci dans le Terminal. Il demande si les modèles restent :

```sh
sh ~/Applications/Omnitalon.app/Contents/Resources/uninstall.sh
```

Après une installation avec le Finder, enlève le `~` au début du chemin. Mettre seulement l'application à la corbeille laisserait ses données et ses modèles sur le disque.

## Ce qu'il contacte

Omnitalon n'a ni compte, ni mesure d'audience, ni serveur. Il écoute seulement sur 127.0.0.1. Il télécharge depuis ces adresses et ne leur envoie rien sur toi :

| Adresse | Pour |
|---|---|
| `github.com`, `release-assets.githubusercontent.com` | llama.cpp |
| `huggingface.co`, `*.hf.co` | les modèles |
| `files.pythonhosted.org` | sous Windows, les bibliothèques Microsoft Visual C++ quand elles manquent |

Chaque téléchargement est contrôlé avec une empreinte écrite dans le programme. Une fois le moteur et les modèles présents, un essai ou une discussion ne télécharge rien.

Le code écrit par les modèles testés s'exécute en WebAssembly, dans un processus séparé, sans accès à tes fichiers ni au réseau.

## Limites

- Les questions mesurent la conversation, les consignes, les résumés, les langues, l'extraction, les longs documents, le code, les outils, le raisonnement et les connaissances, en français ou en anglais. L'écriture créative, le jeu de rôle et les images ne sont pas mesurés.
- Avec 60 questions, la marge est d'environ 9 points autour de 85 %. Deux modèles dans la marge sont affichés à égalité.
- Ferme les jeux et les vidéos pendant un essai : un autre programme qui utilise la carte change les mesures.
- Un seul moteur pour l'instant, llama.cpp. Il n'a pas de version pour les Mac à puce Intel.

## Donner ton avis

Quand quelque chose échoue, *Fichier de diagnostic*, sur l'écran de la panne et dans les réglages, te montre un fichier texte qui décrit ton PC, les derniers essais et ce qui a échoué, sans ton nom, ni celui de ton PC, ni tes dossiers, ni tes discussions. Enregistre-le, relis-le, puis envoie-le à la personne qui t'a proposé Omnitalon, ou joins-le à un ticket GitHub. Si l'interface ne s'ouvre pas, `omnitalon report` écrit le même fichier dans ton dossier Téléchargements.

*Partager ma fiche* et *Signaler sur GitHub* te montrent un texte sans ton nom, ni celui de ton PC, ni tes dossiers. Tu peux le modifier. Il quitte ton PC seulement si tu le copies ou si tu ouvres le formulaire GitHub, qui le reçoit déjà rempli ; il devient public quand tu envoies le formulaire. `omnitalon diag` affiche ce que le programme lit de tes cartes : c'est utile quand une carte n'est pas reconnue.

## Compiler

Go 1.27.5, Node 22.18 ou plus récent, et [uv](https://docs.astral.sh/uv/) (il lance le script qui compile une partie de la bibliothèque Python).

```sh
go run ./tools/assets                          # CPython pour WebAssembly, empreinte contrôlée
(cd web && npm ci && npm run build)            # l'interface, copiée dans internal/server/dist
CGO_ENABLED=0 go build ./cmd/omnitalon
```

`tools/build.sh <version>` construit les archives d'une version, et l'installeur Windows quand Inno Setup est là. Voir [CONTRIBUTING.md](CONTRIBUTING.md) et [docs/architecture.md](docs/architecture.md) (en anglais).

## Remerciements

- [llama.cpp](https://github.com/ggml-org/llama.cpp) fait tourner les modèles.
- Ignis, dont les règles de notation et de statistiques sont reprises ici.
- [wazero](https://github.com/tetratelabs/wazero), [CPython](https://www.python.org/), [SQLite](https://sqlite.org/) avec [go-sqlite3](https://github.com/ncruces/go-sqlite3), [React](https://react.dev/), [Apache ECharts](https://echarts.apache.org/) et [Archivo](https://github.com/Omnibus-Type/Archivo).
- Les personnes qui publient des modèles ouverts.

Tous les composants et leurs licences : [THIRD_PARTY.md](THIRD_PARTY.md). Omnitalon est sous [licence MIT](LICENSE) ; chaque modèle a la sienne, que le plan affiche quand elle pose des conditions.
