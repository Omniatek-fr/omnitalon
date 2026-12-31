package main

import (
	"runtime"
	"strings"
	"sync"

	"github.com/Omniatek-fr/omnitalon/internal/words"
)

// texts are the sentences of the interface, in the language of the terminal.
var texts = sync.OnceValue(func() *words.Words {
	w := words.In(say("fr", "en"))
	if runtime.GOOS == "darwin" {
		w = w.OnMac()
	}
	return w
})

// say gives the text of the terminal in the language of the system. The interface has its own translations.
func say(fr, en string) string {
	if french() {
		return fr
	}
	return en
}

func isFrench(tag string) bool { return strings.HasPrefix(strings.ToLower(tag), "fr") }

func helpText() string {
	return say(`Omnitalon trouve, en mesurant sur ce PC, le meilleur modèle de langage local pour ton besoin.

  omnitalon                       ouvre l'interface dans le navigateur
      --demo                      avec un PC et des modèles inventés, sans rien télécharger
      --port N                    sur ce port (sinon le premier libre de 21100 à 21109)
      --no-browser                affiche l'adresse au lieu d'ouvrir le navigateur
      --data DOSSIER              garde tout dans ce dossier
  omnitalon launch --trial N      lance le modèle choisi par l'essai N (0 : le dernier) et ouvre sa page
  omnitalon stop                  arrête Omnitalon et le modèle lancé
  omnitalon try --need BESOIN     un essai dans le terminal ; Ctrl-C le met en pause, la même commande le reprend
                                  besoins : chat, documents, code, tools, reason ; détails : omnitalon try --help
  omnitalon diag [--out FICHIER]  ce que le programme lit du PC et de ses cartes, sans donnée personnelle
  omnitalon report [--out FICHIER]
                                  écrit dans Téléchargements un fichier de diagnostic, sans donnée personnelle, à envoyer
                                  quand quelque chose ne marche pas
  omnitalon uninstall --models keep|delete
                                  efface ce que le programme a créé, en gardant ou non les modèles téléchargés
  omnitalon version
`, `Omnitalon finds, by measuring on this PC, the best local language model for what you need.

  omnitalon                       opens the interface in the browser
      --demo                      with an invented PC and invented models, nothing to download
      --port N                    on this port (otherwise the first free one from 21100 to 21109)
      --no-browser                prints the address instead of opening the browser
      --data FOLDER               keeps everything in this folder
  omnitalon launch --trial N      launches the model chosen by trial N (0: the last one) and opens its page
  omnitalon stop                  stops Omnitalon and the launched model
  omnitalon try --need NEED       a trial in the terminal; Ctrl-C pauses it, the same command resumes it
                                  needs: chat, documents, code, tools, reason; more: omnitalon try --help
  omnitalon diag [--out FILE]     what the program reads of the PC and of its cards, without personal data
  omnitalon report [--out FILE]   writes a diagnostic file in Downloads, without personal data, to send when something
                                  does not work
  omnitalon uninstall --models keep|delete
                                  removes what the program created, and keeps or deletes the models it downloaded
  omnitalon version
`)
}
