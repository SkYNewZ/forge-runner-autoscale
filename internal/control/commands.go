package control

import (
	"context"
	"errors"
	"forge-runner-autoscale/internal/driver"
	"log/slog"
	"slices"
	"time"
)

type Command struct {
	Action, Name, Provider string
	Minutes                int
	Settings
	End      time.Time
	Revision uint64
	Quote    int64
}

func (e *Engine) Apply(ctx context.Context, t time.Time, c Command) error {
	e.Now = t
	if c.Revision != e.Revision {
		return errors.New("Les réglages ont changé. Actualisez la page.")
	}
	previous := e.State
	previous.Active = slices.Clone(e.Active)
	switch c.Action {
	case "window", "settings":
		if c.Budget < 10000 || c.Budget > 1000000000 || c.MaxRate < 1000 || c.MaxRate > 10000000 || c.Limit < 1 || c.Limit > 10 || c.Limit < len(e.Active) || c.Wait < 1 || c.Wait > 120 || c.Cooldown < 1 || c.Cooldown > 120 || c.Idle < 1 || c.Idle > 180 || e.Prices[e.Provider][c.Type] <= 0 {
			return errors.New("Vérifiez les limites et le type de machine.")
		}
		w := e.Window
		w.Settings = c.Settings
		if c.Action == "window" {
			if !c.End.After(t) || c.End.Sub(t) > 24*time.Hour {
				return errors.New("Choisissez une fin dans les prochaines 24 h.")
			}
			if !e.open(t) {
				w.Start = t
				w.ID = id()
			}
			w.End = c.End
		} else if e.open(t) {
			return errors.New("Modifiez la fenêtre en cours.")
		}
		trial := e.State
		trial.Window = w
		if c.Action == "window" && trial.reserved() > w.Budget {
			return errors.New("Le budget ne couvre pas les runners déjà engagés.")
		}
		e.Window = w
		for i, r := range e.Active {
			if r.Window != "" && r.Window == w.ID && r.Phase != Draining && r.Phase != Deleting {
				e.Active[i].Deadline = w.End
			}
		}
		e.Requested = false
		if c.Action == "window" {
			e.log(t, "Fenêtre autorisée jusqu’au "+w.End.UTC().Format("02/01 à 15:04 UTC"))
		} else {
			e.log(t, "Réglages enregistrés")
		}
	case "stop":
		if e.open(t) {
			e.Window.End = t
		}
		for i := range e.Active {
			e.Active[i].Deadline = t
			if e.Active[i].Phase != Deleting {
				e.Active[i].Phase = Draining
			}
		}
		e.log(t, "Arrêt demandé · fin des jobs en cours")
	case "retire":
		found := false
		for i, r := range e.Active {
			if r.Name == c.Name && driver.ManagedName(r.Name) {
				e.Active[i].Deadline = t
				if r.Phase != Deleting {
					e.Active[i].Phase = Draining
				}
				found = true
			}
		}
		if !found {
			return errors.New("Runner introuvable.")
		}
		e.log(t, "Retrait demandé · "+c.Name)
	case "add":
		if c.Minutes < 1 || c.Minutes > 1440 {
			return errors.New("Choisissez une durée entre 1 minute et 24 heures.")
		}
		if e.Warning != "" || e.Mode == "observe" {
			return errors.New("Création indisponible.")
		}
		cloud := e.clouds[c.Provider]
		if cloud == nil {
			return errors.New("Choisissez un fournisseur configuré.")
		}
		prices, err := cloud.Prices(ctx)
		if err != nil || prices[c.Type] != c.Quote || c.Quote <= 0 {
			return errors.New("Tarif à actualiser.")
		}
		e.Prices[c.Provider] = prices
		if err = e.allow(t, c.Quote, true); err != nil {
			return err
		}
		e.Revision++
		if err = e.launch(ctx, c.Provider, c.Type, time.Duration(c.Minutes)*time.Minute); err != nil {
			slog.Error("launch", "error", err)
			return errors.New("Ajout non confirmé. Vérifiez la liste avant de réessayer.")
		}
		return nil
	default:
		return errors.New("Commande inconnue.")
	}
	e.Revision++
	if err := e.persist(); err != nil {
		e.State = previous
		return errors.New("Enregistrement impossible. Vérifiez le stockage.")
	}
	return nil
}
