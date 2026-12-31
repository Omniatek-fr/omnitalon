# Omnitalon

**Trouve le meilleur modèle de langage local pour ton PC et ton besoin, à partir de mesures.**

[English](README.md)

![La réponse d'Omnitalon](docs/images/answer-fr.png)

Les outils qui conseillent un modèle partent de fiches techniques et de notes publiées. Omnitalon télécharge quelques candidats, leur pose les mêmes questions sur *ton* PC, les chronomètre, essaie leurs réglages, et donne une réponse : ce modèle, avec ces réglages, cette vitesse, cette part de bonnes réponses et sa marge d'erreur. Ensuite il le lance.

Aucune connaissance des moteurs, de la compression ou des lignes de commande n'est nécessaire. Chaque chiffre et chaque réglage est à un clic pour ceux qui les veulent.

> Les images viennent de `omnitalon --demo` : le PC, les modèles et les chiffres y sont inventés.

## État de la bêta

Voici ce qui a été essayé pour de vrai avec les versions jusqu'à 0.1.0-beta.3, et ce qui ne l'est pas :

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
| Mac à puce Apple (M1 ou plus récent) | **Non vérifié** : essayé seulement sur les machines de GitHub, attend les retours de vrais Mac |
| Mac à puce Intel | **Non géré** |

Si une des lignes non vérifiées est ton PC, ton retour compte beaucoup : voir [Donner ton avis](#donner-ton-avis).

## Ce qu'il fait

1. **Ton PC.** Il lit la carte graphique, la mémoire, le disque et les programmes qui occupent la carte.
2. **Ton besoin.** Quatre questions : l'usage (discuter, documents, code, outils, raisonner), la longueur des textes, ta priorité, et si le PC sert à autre chose pendant ce temps.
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
  - **Si le Contrôle intelligent des applications est activé** (Sécurité Windows, Contrôle des applications et du navigateur), Windows bloque les programmes non signés, sans moyen de passer outre. Il décide fichier par fichier. Sur notre machine d'essai, il a bloqué l'installeur, `omnitalonw.exe` et le `omnitalon.exe` de cette version, alors qu'il avait accepté des versions précédentes du même programme. Tu peux essayer `omnitalon.exe` de l'archive zip ; s'il reste bloqué, cette bêta ne peut pas tourner sur ce PC. Ne coupe pas cette protection pour Omnitalon : certaines versions de Windows ne permettent pas de la réactiver.
- **Linux (x64, glibc 2.34 ou plus récente).** Décompresse l'archive et lance `./install.sh`, avec ton propre compte.
- **Mac à puce Apple (M1 ou plus récent, macOS 13.3 ou plus récent).** Voir [Sur un Mac](#sur-un-mac).

Pour visiter sans télécharger de modèle : `omnitalon --demo`.

La désinstallation demande si les modèles téléchargés restent. Les fichiers qu'Omnitalon n'a pas créés ne sont jamais effacés.

### Sur un Mac

Le programme est gratuit et n'a pas la signature payante d'Apple. macOS bloque un tel programme quand un navigateur l'a téléchargé, et le laisse tourner quand c'est le Terminal : la première voie est la plus courte.

**Avec le Terminal.** Ouvre *Terminal* (touches Commande et Espace, tape `Terminal`, puis Entrée), colle cette ligne et appuie sur Entrée :

```sh
(cd "$(mktemp -d)" && curl -fL https://github.com/Omniatek-fr/omnitalon/releases/download/v0.1.0-beta.4/omnitalon-0.1.0-beta.4-macos-arm64.tar.gz | tar xzf - && ./omnitalon-*/install.sh && open ~/Applications/Omnitalon.app)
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

*Partager ma fiche* et *Signaler un problème* te montrent un texte sans ton nom, ni celui de ton PC, ni tes dossiers. Tu peux le modifier. Il quitte ton PC seulement si tu le copies ou si tu ouvres le formulaire GitHub, qui le reçoit déjà rempli ; il devient public quand tu envoies le formulaire. `omnitalon diag` affiche ce que le programme lit de tes cartes : c'est utile quand une carte n'est pas reconnue.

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
