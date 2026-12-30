# Le chiamate dei Gateway a Varco sono cifrate, con un'autorità di Varco

Su Envoy Gateway la Chiave di chi chiama arriva al Verificatore a ogni richiesta ([ADR 0007](0007-verificatore-per-envoy-gateway.md)). Viaggiava in chiaro nel cluster: ora sempre in TLS, senza un'opzione per spegnerlo. Varco ha un'**autorità interna** e con quella fa il certificato del Verificatore. L'Operatore può invece indicare un `Secret` suo, per esempio di cert-manager con una CA interna.

Tutto sta nel nucleo e usa solo risorse standard: due `Secret`, un `ConfigMap` con le autorità e una `BackendTLSPolicy` della Gateway API. Un driver dice soltanto a quale servizio di Varco manda le Chiavi (`Capabilities.Service`). La stessa autorità fa anche il certificato del Registratore, e quello con cui il pannello gli si presenta ([ADR 0005](0005-registrazione-delle-chiamate-su-richiesta.md)).

Non è il Certificato dell'host. Quello resta dell'Operatore (per esempio Let's Encrypt), e Varco non lo fa, non lo legge e non lo cambia. Un'autorità pubblica non firmerebbe comunque un nome interno al cluster.

## Come funziona

- L'autorità dura 10 anni, il certificato 90 giorni e si rinnova quando ne mancano 60. Il rinnovo non tocca il Gateway, che conosce solo l'autorità.
- Un'autorità nuova è data al Gateway prima di usarne un certificato. Il Verificatore aspetta 2 minuti prima di cambiare un certificato ancora buono, e quella vecchia resta fidata per un'ora.
- Senza `BackendTLSPolicy` un Gateway parla HTTP e non lo dice. Varco non scrive niente che chiami il Verificatore finché la chiamata non può essere cifrata, e se la policy sparisce la rifà subito e lo dice nel pannello per 7 giorni.
- I `Secret` li crea vuoti il chart e Varco li riempie. Il permesso di creare un `Secret` non si può limitare a un nome, quello di aggiornarlo sì.
- Il Verificatore legge solo il suo `Secret`. La chiave dell'autorità la legge solo Varco.

## Considered Options

- Lasciare la Chiave in chiaro e documentarlo: scartata, chi legge il traffico del cluster leggerebbe le Chiavi di tutti.
- Un'opzione per spegnere il TLS: scartata, sarebbe rimasta spenta senza che nessuno lo sapesse.
- Richiedere cert-manager: scartata, un'installazione in più per tutti. Chi ce l'ha può usarlo.
- Il certificato fatto da Helm: scartata, si rinnoverebbe solo a un aggiornamento e `helm template` ne farebbe uno diverso ogni volta.
- Il certificato montato come volume: scartata, il kubelet può metterci più di un minuto a mostrarlo.
- Mandare al Verificatore solo l'hash: scartata, richiede impostazioni di Envoy Gateway che spettano all'Operatore.
- La risorsa `Backend` di Envoy Gateway con il TLS dentro, che cancellata dà errore invece di tornare in chiaro: scartata, va abilitata dall'Operatore e vale per un Gateway solo.

## Consequences

- Una causa in più di chiusura totale. Un certificato scaduto, di un'altra autorità o per un altro nome chiude le API Protette, non le apre mai. Con quello di Varco succede solo se Varco resta spento per più di 60 giorni.
- Tra la cancellazione della `BackendTLSPolicy` e la sua copia nuova le Chiavi mandate viaggiano in chiaro, e quelle richieste sono rifiutate. Se Varco è spento la finestra dura finché non riparte.
- Chi può scrivere una `BackendTLSPolicy` o i `ConfigMap` nel namespace di Varco può cambiare di chi si fida il Gateway. Con i `ConfigMap` poteva già scrivere Chiavi.
- Il Verificatore ha due porte. Quella in chiaro serve ai controlli di salute e alle policy della `0.6.0-rc.1`, finché Varco non le sostituisce: non risponde alle domande di questa versione.
- Aggiorna l'ADR 0007, dove la Chiave viaggiava in chiaro.
