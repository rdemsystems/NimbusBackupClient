# Salvanza for Proxmox Backup Server: client Windows e Linux per Proxmox Backup Server

[🇬🇧 English](README.md) · [🇫🇷 Français](README.fr.md) · [🇮🇹 Italiano](README.it.md) · [🇩🇪 Deutsch](README.de.md) · [🇪🇸 Español](README.es.md) · [🇷🇺 Русский](README.ru.md) · [🇨🇳 中文](README.zh.md) · [🇯🇵 日本語](README.ja.md) · [🇬🇷 Ελληνικά](README.el.md) · [🇷🇴 Română](README.ro.md) · [🇸🇪 Svenska](README.sv.md) · [🇸🇦 العربية](README.ar.md) · [🇮🇷 فارسی](README.fa.md)

> ℹ️ I README tradotti sono realizzati a partire da questo README in inglese; dove i testi differiscono, quello aggiornato è il README in inglese.

> 🌿 **Branch:** le versioni pubblicate sono costruite da `master`. Il codice più recente è sul branch [`develop`](https://github.com/salvanza/salvanza_client/tree/develop), ed è lì che vanno le pull request: vedi [CONTRIBUTING.md](CONTRIBUTING.md).

> ⚠️ **Avviso su marchi e affiliazione.** Questo è un **progetto comunitario indipendente**, non un prodotto ufficiale Proxmox: **non è affiliato a Proxmox Server Solutions GmbH, né approvato o sponsorizzato da essa**. **Proxmox®** è un marchio registrato di Proxmox Server Solutions GmbH nell'UE, negli Stati Uniti e in altri paesi, e viene usato qui **solo** per indicare la compatibilità. Seguendo le linee guida di Proxmox sui propri marchi (i marchi registrati non devono comparire nei nomi di prodotti o app: ad esempio "XY App for Proxmox Virtual Environment" e non "Proxmox XY App"), **il client senza marchio è stato rinominato**: il prodotto prima chiamato *Proxmox Backup Client* ora si chiama **Salvanza for Proxmox Backup Server** (in breve Salvanza), un nome che non contiene il marchio Proxmox. Le regole esatte sono nel [media kit di Proxmox](https://www.proxmox.com/en/about/company-details/media-kit).

[![Licenza](https://img.shields.io/badge/license-GPLv3-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/salvanza/salvanza_client)](https://github.com/salvanza/salvanza_client/releases)
[![Documentazione](https://img.shields.io/badge/docs-manuals-orange)](docs/manual/README.md)

**Salvanza for Proxmox Backup Server (in precedenza Proxmox Backup Client) è un client di backup open source (GPL-3.0) per Proxmox Backup Server (PBS), per Windows e Linux.** Esegue il backup delle cartelle come archivi di file sfogliabili e di intere macchine come immagini disco avviabili, a orari stabiliti, quando succede qualcosa sul computer, quando il server di backup è raggiungibile, o su richiesta. Ripristina qualsiasi cosa, da un singolo file a un'intera macchina: sullo stesso computer, su una macchina sostitutiva o in una macchina virtuale Proxmox VE.

Sito del progetto: **[salvanza.org](https://salvanza.org/)** · Codice sorgente, release e issue: **[github.com/salvanza/salvanza_client](https://github.com/salvanza/salvanza_client)**

**Sistemi supportati:** Windows 10 e 11 e Windows Server dal 2016 al 2025, Linux (pacchetti deb, rpm e Arch), e la riga di comando anche su macOS, FreeBSD, OpenBSD, NetBSD e Solaris. Windows 7, 8 e 8.1 e Windows a 32 bit hanno build separate opzionali, e i computer più vecchi (Windows XP, processori a 32 bit) possono essere salvati e ripristinati per intero con la ISO di ripristino. La tabella completa: [Sistemi supportati](docs/COMPATIBILITY.md) (in inglese).

È una **suite di strumenti**:

- **L'app Salvanza**, `salvanza-gui` (nata da RDEM Systems come Nimbus Backup GUI, rielaborata ed estesa da mjb-is): l'app per Windows e Linux. Set di backup che partono da attivatori (orari stabiliti, eventi del computer, il server di nuovo raggiungibile), backup di cartelle e di dischi interi con snapshot coerenti (VSS su Windows, elastio-snap/dattobd su Linux), ripristino di file dai backup di cartelle e di macchine con tutte le opzioni di ripristino, Recupero e Rollback, più server PBS e la gestione dei backup su di essi, cifratura lato client con chiavi master e un servizio in background, `salvanza-svc`, che esegue i set di backup anche senza utenti connessi.
- **`salvanza-cli`**, un unico strumento da riga di comando con un sottocomando per ogni attività:
  - **`salvanza-cli backup-folder`**: backup di cartelle (pxar) con deduplicazione e rilevamento delle modifiche.
  - **`salvanza-cli backup-disk`**: backup a caldo di dischi interi (fidx) di macchine Windows e Linux. Dopo il ripristino l'immagine è avviabile.
  - **`salvanza-cli attach-nbd`**: collega un backup di disco come dispositivo a blocchi NBD (Linux).
  - **`salvanza-cli restore`** e i comandi del client ufficiale per elenco, snapshot, gruppi, prune, namespace, task e chiavi, così i server e i computer senza l'app possono ripristinare e gestire i backup da riga di comando.
- **Una ISO di ripristino bare-metal** (Salvanza-BMR) basata su Clonezilla Live, con un ripristino guidato dall'accensione al riavvio e una procedura guidata che esegue il backup di un intero computer che non può eseguire il client.
- **Ripristino su un disco più piccolo** quando i dati ci stanno: la ISO di ripristino riduce una partizione strada facendo, mantiene gli ID del disco e delle partizioni e non scrive mai nel backup ([come](docs/manual/BMR.md#8-restoring-onto-a-smaller-disk)).

> Parole chiave: salvanza · client proxmox backup server windows · client PBS · backup VSS Windows · backup offsite immutabili · da fisico a virtuale (P2V) · ripristino bare-metal · interfaccia Proxmox Backup Server.

## 💡 Perché usare questo client

Il `proxmox-backup-client` ufficiale è uno strumento a riga di comando per Linux. Questo client funziona con lo stesso server e gli stessi formati di backup, e in più offre:

- **Windows.** Non esiste un client ufficiale per Windows. Qui ci sono strumenti a riga di comando e un'app, backup di cartelle tramite snapshot VSS e backup a caldo di dischi interi.
- **Un'app per Windows e Linux**: set di backup che partono a orari stabiliti, quando il computer si avvia, si riattiva, qualcuno accede o resta inattivo, o quando il loro server è raggiungibile, eseguiti da un servizio in background senza che nessuno debba essere connesso, ripristino con ricerca, Recupero e Rollback, report ed e-mail.
- **Macchine intere**: immagini disco avviabili, singoli file recuperati da esse e una ISO di ripristino bare-metal guidato, sullo stesso computer, su nuovo hardware o in una macchina virtuale Proxmox VE.
- **I dettagli dei file Windows conservati**: permessi NTFS, attributi, stream di dati alternativi di qualsiasi dimensione, attributi estesi, date di creazione e di accesso, hard link, date a 100 ns, nomi brevi, ID oggetto, etichette di integrità e collegamenti vengono registrati con ogni backup di cartella, i file che l'account non ha il permesso di leggere vengono salvati anch'essi se l'esecuzione avviene come amministratore, i file EFS restano cifrati, e il ripristino di questo client rimette tutto al suo posto.
- **Nessun vincolo**: ciò che questo client salva si ripristina con il client ufficiale, e ciò che salva il client ufficiale si ripristina con questo (vedi sotto).

<a id="-new-in-21"></a>
## 🆕 Novità della 2.1

Le grandi novità:

- **Una finestra in modalità testo: `salvanza-cli tui`.** L'app in un terminale, per server, sessioni SSH e computer senza desktop, compresa la console testuale di Linux. Set di backup per cartelle e dischi interi (avviare, mettere in pausa, fermare, modificare, aggiungere), ripristino con una ricerca tra gli snapshot e tutte le opzioni di ripristino (anche per i backup cifrati e i file all'interno delle immagini disco), Recupero e Rollback, server PBS, chiavi di cifratura e chiavi master, gestione dei backup su un server, condivisioni di rete, preferenze, cronologia, il registro dei messaggi e i file di log. Vedi il [manuale della finestra in modalità testo](docs/manual/TUI.md).
- **Ripristino bare-metal su un disco più piccolo.** Un backup di macchina richiedeva un disco grande almeno quanto quello salvato. La ISO di ripristino ora controlla se i dati ci stanno, mostra il piano, riduce una partizione strada facendo, mantiene gli ID del disco e delle partizioni e non scrive mai nel backup. Windows e Linux, MBR e GPT, UEFI e BIOS. Anche la procedura guidata di ripristino è più chiara, e ogni versione ha la propria ISO. Vedi [Ripristino su un disco più piccolo](docs/manual/BMR.md#8-restoring-onto-a-smaller-disk).
- **Backup di un intero computer dalla ISO di ripristino.** Per un computer che non può eseguire Salvanza (Windows XP, un vecchio Linux) o che non si avvia più: la seconda voce del menu della ISO salva i suoi dischi come un normale backup di macchina, che la procedura guidata di ripristino elenca. Entrambe le procedure guidate possono tenere i dati del server su una chiavetta USB, protetti da una password. Vedi [Backup di un intero computer dalla ISO](docs/manual/BMR.md#10-backing-up-a-whole-computer-from-the-iso).
- **Build opzionali per i computer più vecchi.** Installer separati per Windows 7, 8 e 8.1 (`windows7-x64`) e per Windows da 7 a 10 a 32 bit (`windows7-x86`), compilati dallo stesso codice con go-legacy-win7, una versione della comunità di Go che rimette il supporto per Windows 7; senza impegno, senza garanzia. E una ISO di ripristino a 32 bit (`Salvanza-BMR-<version>-x86.iso`) per i computer il cui processore non può eseguire programmi a 64 bit, con entrambe le procedure guidate: provata con Windows XP su un processore solo a 32 bit. Sono in ogni release dalla 2.1 in poi, sotto "Legacy systems"; vedi [Build opzionali](#optional-builds-for-older-computers) più avanti.
- **I set di backup partono da attivatori, e i portatili fanno il backup di notte.** La scheda **Quando eseguire** di un set (prima la scheda Pianificazione) elenca i suoi attivatori, e una pianificazione oraria è solo uno dei tre tipi:
  - **A orari stabiliti**: le pianificazioni di sempre, più di una per set, ognuna con la propria scelta di riattivare il computer dalla sospensione o dall'ibernazione per le sue esecuzioni, di attendere il server se non è raggiungibile all'orario previsto, e di eseguirsi solo su alcune reti.
  - **Quando il server è raggiungibile**: un portatile fa il backup appena torna a casa o sulla VPN, al massimo ogni N ore, facoltativamente solo su alcune reti o tipi di connessione e non sulle connessioni a consumo.
  - **Quando succede qualcosa su questo computer**: quando si avvia, si riattiva dalla sospensione o dall'ibernazione, qualcuno accede, o nessuno lo usa da N minuti, al massimo ogni N minuti, ore o giorni.

  Il computer resta acceso mentre un backup è in corso. A batteria, un set può attendere di essere collegato alla corrente o di avere carica sufficiente, e annullare un backup quando la carica scende troppo. Al termine del backup, il computer può tornare in sospensione, andare in ibernazione o spegnersi. Sui portatili Windows con Modern Standby è Windows a decidere se rispettare la riattivazione, quindi lì non è garantita (la sezione "Waking the computer" del manuale spiega il metodo affidabile). I set salvati con la 2.0 continuano a funzionare come prima. Vedi [Quando eseguire](docs/manual/GUI.md#63-when-to-run-tab).

- **I backup cifrati sono compressi**, come li comprime proxmox-backup-client, quindi occupano meno spazio sul datastore e richiedono meno tempo per l'invio. Ogni server con una chiave ha un interruttore **Comprimi i backup cifrati**: spento, i backup restano leggibili dalla versione 2.0 e dalle sue ISO di ripristino. Ogni backup ora registra la versione che l'ha creato, così una versione più vecchia che incontra una forma più recente dice quale versione serve invece di fallire a metà. La compressione si può anche disattivare del tutto (il livello Nessuna), per i dati che non si comprimono. Vedi [Scheda Cifratura](docs/manual/GUI.md#encryption-tab).
- **Le esclusioni funzionano come il `.pxarexclude` del client ufficiale.** I modelli sono letti in ordine e decide l'ultimo che corrisponde. Un modello che inizia con `!` riprende ciò che i precedenti avevano escluso, quindi `*`, `!**/`, `!*.pst` salva ogni cartella e, al loro interno, solo i file `.pst`. `**` attraversa un numero qualsiasi di cartelle (`**/cache`), e un modello che termina con `/` corrisponde solo alle cartelle. Un elenco senza `!` esclude esattamente ciò che escludeva prima. Vedi [Esclusioni](docs/manual/GUI.md#exclusions).
- **Un backup di cartella su Linux percorre ciò che percorre il client ufficiale.** Resta sul file system della cartella salvata (`-all-file-systems` e `-include-dev` cambiano questo comportamento), non entra mai in `/proc`, `/sys` e negli altri file system virtuali, segue i file `.pxarexclude` e può escludere `lost+found` e i file marcati no dump. `-exclude-style official` legge i modelli secondo le regole del client ufficiale, e `-dry-run` mostra cosa farebbe un backup senza un server. La scheda Esclusioni dell'app e l'editor dei set della finestra di testo hanno tutte queste scelte e una prova a secco; i set Linux salvati prima della 2.1 continuano a salvare ogni file system. Vedi [Cosa percorre un backup su Linux](docs/manual/CLI.md#what-a-linux-backup-walks).
- **I backup portano ciò che conserva il client ufficiale, in entrambe le direzioni.** Su Linux, macOS, FreeBSD, NetBSD, Solaris e illumos l'archivio contiene attributi estesi, ACL, hard link, FIFO, socket e nodi di dispositivo, e su Linux anche le capability dei file, gli attributi dei file e gli ID di progetto delle quote, negli stessi record di `proxmox-backup-client`, così ogni client ripristina con essi i backup dell'altro. Anche i collegamenti simbolici e le giunzioni di Windows vengono salvati e ripristinati. Vedi [Permessi, attributi e date](docs/manual/CLI.md#permissions-attributes-and-dates).
- **Tutte le opzioni di ripristino nell'app e nella finestra di testo.** Liste di controllo degli accessi, attributi estesi, permessi, proprietari e date, ciascuno a sé, cosa può sostituire un file esistente, selezione dei file per modello, ripristino sul posto e una verifica, le stesse scelte di `salvanza-cli restore`. Un ripristino come root su Unix può assegnare a ogni file un unico proprietario o associare i numeri di utente e di gruppo ad altri (`-owner`, `-map-uid`, `-map-gid` e i campi Proprietari nell'app e nella finestra di testo). Un backup Unix ripristinato su Windows scrive i suoi proprietari e le sue modalità in `unix-permissions.salvanza.sh`. Vedi [Scegli dove e come](docs/manual/GUI.md#94-choose-where-and-how).
- **Gestire un server dall'app e dalla finestra di testo.** La pagina **Gestisci** dell'app e la schermata 0 della finestra di testo fanno ciò che fanno i comandi `snapshot`, `group`, `prune`, `garbage-collect`, `namespace` e `task` della riga di comando: note e protezione, rimozione di snapshot e gruppi, prune con anteprima, namespace, uso del datastore, garbage collection e task del server. Vedi [Gestire un server](docs/manual/GUI.md#18-manage-a-server).
- **Chiavi master, backup solo firmati e nuove passphrase nell'app e nella finestra di testo.** Crea una chiave master per poter recuperare una chiave di cifratura persa da qualsiasi snapshot, salva i backup non cifrati ma firmati e assegna a una chiave una nuova passphrase. Vedi [Scheda Cifratura](docs/manual/GUI.md#encryption-tab).
- **Il download della ISO di ripristino bare-metal corrisponde all'app.** **Tools > Download Bare Metal Restore ISO** (Strumenti > Scarica ISO di ripristino bare-metal) apre la pagina della release della versione installata, la cui ISO ripristina tutto ciò che quella versione scrive.

Inoltre: i file delle release si chiamano `<name>-<version>-<system>-<processor>` (ad esempio `Salvanza-2.1.0-windows-x64.msi`; il CHANGELOG elenca i nomi vecchi e nuovi), i log delle esecuzioni sono tenuti in un file a settimana invece che in un file per esecuzione, il test di connessione dice cosa può fare l'account sul datastore, un ripristino rimette i permessi della cartella che crea e lascia stare quelli delle cartelle già esistenti, e circa 28 correzioni. Vedi il [CHANGELOG](CHANGELOG.md).

<a id="-new-in-20"></a>
## 🆕 Novità della 2.0

La versione 2.0 porta nel progetto un ampio lavoro sulla GUI, sul servizio in background e sul motore di backup (vedi il [CHANGELOG](CHANGELOG.md)). Rispetto alla 1.2:

- **L'app si connette al servizio in background con i diritti di amministratore.** Con il servizio installato, i server PBS e i set di backup del computer appartengono al servizio, e solo il servizio legge la propria cartella delle impostazioni. L'app chiede una volta i diritti di amministratore per connettersi (UAC su Windows, pkexec su Linux; su un account standard, nome e password di un amministratore). Solo un piccolo programma ausiliario viene elevato, e l'app tiene il token del servizio solo in memoria. Chi non può rispondere alla richiesta può scegliere **Usa le mie impostazioni** e mantenere i propri server e set di backup, che vengono eseguiti mentre l'app è aperta; in seguito **Connetti** propone di copiarli in quelli del computer. L'app stessa funziona senza diritti di amministratore e offre **Riavvia come amministratore** quando un'operazione li richiede. Vedi la sezione 15 del [manuale della GUI](docs/manual/GUI.md#connecting-to-the-background-service).
- **L'app verifica di parlare davvero con il servizio.** Prima di inviare qualsiasi cosa all'API locale del servizio, l'app controlla chi risponde: il processo del servizio stesso su Windows, un socket di proprietà di root su Linux. Un programma che occupa la porta mentre il servizio è fermo non riceve nulla.
- **Set di backup con più pianificazioni ciascuno**, da ogni pochi minuti a una volta l'anno (l'ultimo giorno del mese, il 2° martedì), ognuna descritta a parole con le sue prossime 3 esecuzioni.
- **Backup incrementali di cartelle** con il rilevamento delle modifiche del client ufficiale (modalità Dati e Metadati): i file non modificati non vengono riletti.
- **Backup macchina più veloci** che saltano lo spazio libero, il file di paging e il file di ibernazione, e scrivono zeri al posto dei settori illeggibili invece di fallire.
- **Più backup contemporaneamente** (**Numero massimo di backup simultanei**, da 1 a 8, predefinito 3), anche nel servizio in background, ciascuno con il proprio snapshot, il proprio registro, Pausa e Ferma.
- **Limiti di velocità** per l'invio a PBS, lo scaricamento da PBS e la lettura dei dischi, ciascuno un unico budget condiviso da tutto ciò che è in esecuzione nello stesso momento.
- **Recupero e Rollback** per i set di backup di cartelle e di macchine, nella GUI e da riga di comando.
- **File recuperati dai backup macchina**: sfoglia i volumi NTFS, FAT, exFAT, ext2/3/4 e XFS all'interno di un'immagine disco e ripristina singoli file.
- **Chiavi di cifratura da conservare**: salvane una copia, stampa una chiave su carta con un codice QR e importa una chiave da un file, dalla fotocamera, da una foto o da testo digitato.
- **I set di backup macchina riconoscono i dischi dalla loro identità**, così un disco che cambia numero dopo una modifica hardware resta quello di cui si esegue il backup, e un disco mancante fa fallire l'esecuzione invece di far eseguire il backup di un altro disco.
- **Si possono escludere partizioni da un backup macchina**: spunta sotto ogni disco le partizioni di cui eseguire il backup. Una partizione esclusa non viene letta né inclusa nello snapshot ed entra nell'immagine come zeri, quindi un ripristino la restituisce al suo posto e con la sua dimensione, vuota e non formattata. Il selettore dei dischi evidenzia le partizioni di cui un disco ripristinato ha bisogno per avviarsi.
- **Backup macchina Linux con elastio-snap o dattobd.** Un set macchina Linux può disattivare gli snapshot e leggere i dischi a caldo, ma solo se il suo proprietario spunta che accetta che il backup possa essere incoerente.
- **Ogni utente può scegliere il proprio tema di colori** nell'app senza marchio. Un'app con marchio mantiene i colori del suo marchio.
- **Abilita e disabilita un set di backup** dal suo editor oltre che dal suo menu, con un avviso al salvataggio quando un set non verrebbe eseguito così come è salvato (disabilitato, nessuna pianificazione attiva, un problema di snapshot, un disco mancante).
- **Un unico strumento da riga di comando, `salvanza-cli`**, con i sottocomandi `backup-folder`, `backup-disk` e `attach-nbd` al posto dei tre strumenti separati; i loro nomi precedenti funzionano ancora.
- **Pacchetti Linux** (`.deb`, `.rpm` e Arch), con pacchetto `salvanza` e servizio `salvanza.service`, insieme al servizio in background.
- **Una ISO di ripristino bare-metal guidata**, che ripristina anche in una macchina virtuale vuota (P2V). Una macchina di cui è stato eseguito il backup come macchina virtuale Proxmox VE può anche essere ripristinata direttamente da PBS in Proxmox VE, come qualsiasi VM di cui Proxmox VE stesso abbia eseguito il backup.
- **Build con marchio**: gli stessi binari sono distribuiti come installer Salvanza, Nimbus Backup ed Etitech Backup, ognuno con i propri nomi di programma e le proprie cartelle delle impostazioni.
- **19 lingue dell'interfaccia.**

## 🔁 Aggiornamento da Proxmox Backup Client

Salvanza è il nuovo nome di Proxmox Backup Client, e l'aggiornamento è automatico. L'installazione di Salvanza (l'MSI o il pacchetto Linux) rimuove l'installazione precedente di Proxmox Backup Client, o quella di un altro marchio, e il relativo servizio in background. Al primo avvio, Salvanza trasferisce le impostazioni precedenti (server PBS, chiavi, set di backup e cronologia) da `C:\ProgramData\ProxmoxBackupClient`, `%APPDATA%\ProxmoxBackupClient`, `~/.proxmox-backup-guardian` o `/var/lib/proxmoxbackupclient`, e conserva una copia datata dei file delle impostazioni nella nuova cartella, sotto `pre-salvanza-<date>`. I tuoi backup su PBS non vengono toccati.

| Prima | Ora |
|---|---|
| `ProxmoxBackupClient.exe`, `ProxmoxBackupClientSVC.exe` | `salvanza-gui.exe`, `salvanza-svc.exe` (servizio Windows `salvanza-svc`) |
| `proxmoxbackup-directory`, `proxmoxbackup-machine`, `proxmoxbackup-nbd` | `salvanza-cli backup-folder`, `salvanza-cli backup-disk`, `salvanza-cli attach-nbd` (i nomi precedenti funzionano ancora) |
| `C:\Program Files\ProxmoxBackupClient`, `C:\ProgramData\ProxmoxBackupClient` | `C:\Program Files\Salvanza`, `C:\ProgramData\Salvanza` |
| Pacchetto e servizio Linux `proxmoxbackupclient` | Pacchetto `salvanza`, servizio `salvanza.service`, impostazioni in `/var/lib/salvanza`, le tue in `~/.salvanza` |

## ⭐ Cosa fa, con risultati misurati

| | Risultato |
|---|---|
| **Backup incrementali di cartelle** | Una condivisione di file da 480,9 GB con 761.866 file: prima esecuzione 4 h 17 min, ogni esecuzione successiva da 10 a 15 minuti. I file non modificati non vengono nemmeno aperti (rilevamento delle modifiche Metadati, come nel client ufficiale). |
| **Backup macchina veloci** | Lo spazio libero, il file di paging e il file di ibernazione non vengono letti, e lo spazio vuoto del disco non viene sottoposto a hash. Il disco da 1 TB di un portatile, con 373 GB occupati, è passato da una durata tra 1 h 23 min e 1 h 44 min a soli 38 minuti. |
| **Collegamenti lenti e a consumo** | Vengono inviati solo i dati nuovi, compressi, e l'app mostra quanto ha davvero attraversato la rete. Un piccolo PC Linux in una sede remota con connessione 4G (4,8 Mbit/s in upload): l'intera immagine del suo disco da 128 GB più la sua cartella home in 11 minuti, con circa 172 MiB trasferiti. |
| **File recuperati dai backup macchina** | L'unità C: da 127 GB di un portatile, con 430.000 file, viene elencata in 4-15 secondi. Prima non viene montato né scaricato nulla. |
| **Ripristino bare-metal** | Avvia la ISO (chiavetta USB, CD o rete), inserisci i dati di PBS, scegli il backup: una macchina Windows da 32 GB era di nuovo alla schermata di accesso 8 minuti dopo l'accensione. |
| **Recupero** | Dopo l'eliminazione di 39 GB da una condivisione di 761.000 file, una ricerca di Recupero sugli ultimi 7 giorni di backup ha trovato esattamente quei file in circa un minuto e li ha rimessi al loro posto. |
| **Fedeltà del ripristino** | Permessi NTFS, attributi, stream di dati alternativi, attributi estesi, hard link, collegamenti, EFS, file sparsi e compressi, date di creazione, di accesso e delle cartelle su Windows; modalità, proprietari, ACL, attributi estesi, capability dei file, hard link, file speciali e collegamenti simbolici su Linux, macOS, sui BSD e su Solaris, per quanto ciascun sistema li prevede. |

## 📖 Manuali utente

| Manuale | Contenuto |
|---|---|
| **[Manuale della GUI](docs/manual/GUI.md)** | Installazione, server PBS e chiavi di cifratura, set di backup e pianificazioni, backup incrementali, avanzamento, ripristino, Recupero, Rollback, gestione di un server, Report, registri, Preferenze, il servizio in background, risoluzione dei problemi |
| **[Manuale della finestra in modalità testo](docs/manual/TUI.md)** | `salvanza-cli tui`: l'app in un terminale, per server e sessioni SSH: ogni schermata e ogni tasto |
| **[Manuale della riga di comando](docs/manual/CLI.md)** | `salvanza-cli backup-folder`, `backup-disk`, `attach-nbd`, `restore`, i comandi di elenco e gestione e `key`: tutte le opzioni, file di configurazione, codici di uscita, pianificazione |
| **[Manuale del ripristino bare-metal](docs/manual/BMR.md)** | La ISO di ripristino, passo per passo; dischi più piccoli; backup `vm` su Proxmox VE; da fisico a virtuale; hardware diverso; backup di un intero computer dalla ISO; la ISO a 32 bit |
| [Scenari di ripristino](docs/RESTORE_GUIDE.md) | Quale ripristino usare e quando |
| [Indice dei manuali](docs/manual/README.md) | Una panoramica dei manuali |

Gli stessi manuali sono integrati nell'app (**Guida**, F1), quindi funzionano offline e corrispondono alla versione installata.

<a id="-download"></a>
## 📦 Download

👉 **[Scarica l'ultima release](https://github.com/salvanza/salvanza_client/releases)**

| Hai | Usa |
|---|---|
| Windows | L'**installer MSI**, `Salvanza-<version>-windows-x64.msi`. Installa l'app, il servizio in background e `salvanza-cli` in `C:\Program Files\Salvanza`, aggiunge quella cartella al PATH, avvia il servizio e aggiunge una voce nel menu Start. Gli installer con marchio (`NimbusBackup-<version>-windows-x64.msi`, `EtitechBackup-<version>-windows-x64.msi`) sono la stessa build con un altro marchio |
| Debian, Ubuntu, Mint | `sudo apt install ./salvanza_<version>_amd64.deb` |
| Fedora | `sudo dnf install ./salvanza-<version>-*.rpm` |
| Arch | Il pacchetto generato da [packaging/arch/PKGBUILD](packaging/arch/PKGBUILD) (`make pkgarch`) |
| Slackware, Alpine e altri Linux senza pacchetto | L'archivio del servizio, `salvanza-service-<version>-linux-x64.tar.gz`: il servizio in background e `salvanza-cli`, senza l'app. Estrailo ed esegui `sh install.sh` come root ([come](docs/manual/GUI.md#linux-without-a-package-slackware-alpine-and-others)) |
| macOS | L'archivio del servizio per macOS, `salvanza-service-<version>-macos-arm64.tar.gz` (Apple silicon) o `-macos-x64.tar.gz` (Intel): il servizio in background e `salvanza-cli`, configurato con la finestra di testo (`sudo salvanza-cli tui`). Estrailo ed esegui `sudo sh install.sh` ([come](docs/manual/CLI.md#macos-the-background-service)) |
| Solo la riga di comando | Gli archivi `salvanza-cli` per piattaforma |
| Una macchina da ripristinare | La ISO di ripristino bare-metal ([manuale del ripristino bare-metal](docs/manual/BMR.md#3-get-the-iso-and-make-the-boot-media)), oppure compilala tu stesso ([più avanti](#-bare-metal-restore-iso)) |
| Windows 7, 8 o 8.1, Windows a 32 bit, o un computer solo a 32 bit | Le build opzionali ([più avanti](#optional-builds-for-older-computers)) |

Quando una release non include un pacchetto Linux, compilalo con `make deb`, `make pkgfedora` o `make pkgarch` ([BUILD.md](BUILD.md), [packaging/debian/README.md](packaging/debian/README.md)).

<a id="optional-builds-for-older-computers"></a>
### Build opzionali per i computer più vecchi

Sono compilate dallo stesso codice e sono in ogni release dalla 2.1 in poi, sotto "Legacy systems". Sono senza impegno e senza garanzia, anche sulle prestazioni: se una non si compila, quella release esce senza di essa e le sue note lo dicono.

| Hai | Usa |
|---|---|
| Windows 7, 8 o 8.1, o Server 2008 R2 o 2012 (64 bit) | `Salvanza-<version>-windows7-x64.msi`, compilato con go-legacy-win7, una versione della comunità di Go che rimette il supporto per Windows 7 che il Go ufficiale ha tolto. Può ricevere le correzioni di sicurezza di Go più tardi della build principale. L'app richiede WebView2 Runtime 109 ([come](docs/manual/GUI.md#windows-7-a-separate-build-best-effort)). Provato su Windows 7 Professional SP1 |
| Windows a 32 bit 7, 8, 8.1 o 10 | `Salvanza-<version>-windows7-x86.msi`, la stessa build per Windows a 32 bit. Si rifiuta di installarsi su Windows a 64 bit. Provato su Windows 7 Ultimate SP1 e Windows 10 (32 bit) |
| Un computer il cui processore non può eseguire programmi a 64 bit (molti computer con Windows XP) | `Salvanza-BMR-<version>-x86.iso`, la ISO di ripristino basata sull'ultima versione a 32 bit di Clonezilla, con la procedura guidata di ripristino e la Procedura guidata di backup dell'intero computer ([la ISO a 32 bit](docs/manual/BMR.md#12-the-32-bit-iso-for-computers-without-64-bit-support)). Provata con Windows XP |

Scaricale dalla [pagina delle release](https://github.com/salvanza/salvanza_client/releases). Per una build di sviluppo: in **Actions** di GitHub, un'esecuzione manuale di **Build and Release** con **Also build the Windows 7 installers** e **Also build the 32-bit restore ISO** spuntati le fornisce negli **Artifacts** dell'esecuzione. Oppure compilale con `make msi-win7`, `make msi-win7-x86` e `make clonezilla-x86` ([BUILD.md](BUILD.md)). I computer più vecchi che non si avviano da una chiavetta USB possono avviare la ISO da un CD.

I pacchetti Linux installano una sola voce di menu, **Salvanza for Proxmox Backup Server**, che avvia l'app con il tuo utente. Una nuova installazione attiva il servizio in background (`salvanza.service`); un aggiornamento mantiene la scelta che hai fatto. Il pacchetto `salvanza` sostituisce i precedenti pacchetti `proxmoxbackupclient` e `pbsgo`. I pacchetti richiedono polkit (pkexec), che l'app usa per connettersi al servizio.

> ⚠️ **Windows segnala "virus rilevato" (ad es. `Trojan:Win32/Sabsik.FL.A!ml`) o mostra un avviso di SmartScreen?**
> È un **falso positivo noto** per le applicazioni Go/Wails: *non* è un virus. Il suffisso `!ml` indica un rilevamento da parte di un modello di machine learning che segnala gli eseguibili *non firmati e poco comuni*. Verifica il download come mostrato qui sotto.

### 🔎 Verificare un download

Ogni release fornisce i checksum SHA-256 (`SHA256SUMS.txt`, riportati anche nella pagina della release) e un'**attestazione di provenienza firmata**: la prova crittografica che il file è stato prodotto dalla CI di questo repository, a partire da un commit preciso.

```powershell
Get-FileHash .\Salvanza-<version>-windows-x64.msi -Algorithm SHA256   # compare with SHA256SUMS.txt
gh attestation verify .\Salvanza-<version>-windows-x64.msi --repo salvanza/salvanza_client
```

Su Linux: `sha256sum -c SHA256SUMS.txt --ignore-missing`.

Quando gli installer di una release risultano puliti su VirusTotal, la pagina della release rimanda ai rapporti.

> ℹ️ **Firma del codice:** i binari Windows **non sono ancora firmati con Authenticode** (è in attesa un certificato OSS tramite [SignPath Foundation](https://signpath.org)). Nel frattempo la provenienza è garantita dall'attestazione e dai checksum indicati sopra.

## 🚀 Avvio rapido (GUI)

1. Installalo: l'MSI su Windows, il pacchetto `.deb`, `.rpm` o Arch su Linux ([Download](#-download)).
2. Avvia **Salvanza for Proxmox Backup Server**. Gli installer configurano il servizio in background, quindi l'app chiede una volta i diritti di amministratore per connettersi (UAC su Windows, la tua password tramite pkexec su Linux). Se non puoi concederli, scegli **Usa le mie impostazioni**.
3. Aggiungi il tuo server PBS in **Preferenze > Informazioni account** e verificalo con **Test**.
4. Crea un set di backup (o un backup una tantum) e seleziona le cartelle o i dischi di cui eseguire il backup.
5. Nella sua scheda **Quando eseguire**, aggiungi un attivatore: orari stabiliti, qualcosa che succede sul computer, o quando il server è raggiungibile. Con il servizio in background, viene eseguito che ci sia o no un utente connesso.

Il [manuale della GUI](docs/manual/GUI.md) descrive ogni passaggio.

### 🪟 Installazione automatica / silenziosa (MSI)

L'MSI rispetta l'opzione silenziosa standard di Windows Installer, più proprietà pubbliche per ogni valore predefinito:

```powershell
# Silent install with the defaults (service: Automatic + started)
msiexec /i Salvanza-<version>-windows-x64.msi /quiet

# Silent install that installs the service but does NOT enable/autostart it
# (created as Manual and left stopped)
msiexec /i Salvanza-<version>-windows-x64.msi /quiet SERVICEAUTOSTART=0

# Silent install that also applies a settings file exported from another computer
msiexec /i Salvanza-<version>-windows-x64.msi /quiet CONFIGFILE="C:\Deploy\settings.json"

# Custom directory + verbose install log
msiexec /i Salvanza-<version>-windows-x64.msi /quiet INSTALLFOLDER="D:\Apps\Salvanza" /L*v "C:\Temp\install.log"

# Silent uninstall (KEEP_CONFIG=0 also purges %ProgramData%\Salvanza)
msiexec /x Salvanza-<version>-windows-x64.msi /quiet KEEP_CONFIG=0
```

| Proprietà | Predefinito | Significato |
| --- | --- | --- |
| `SERVICEAUTOSTART` | `1` | `0` = servizio installato come **Manuale** e lasciato **arrestato**: installato, ma mai abilitato né avviato automaticamente |
| `AUTOSTART` | `0` | `1` = avvia l'app nell'area di notifica all'accesso di ogni utente (la casella **Start Salvanza for Proxmox Backup Server when a user signs in** dell'installer). Se non è indicata, un aggiornamento mantiene la scelta della versione installata |
| `DESKTOPSHORTCUTS` | `1` | `0` = nessun collegamento sul desktop (la voce nel menu Start viene sempre aggiunta) |
| `CONFIGFILE` | | Percorso completo di un file salvato con **Preferenze > Esporta impostazioni...**: i suoi server PBS e set di backup vengono uniti prima dell'avvio del servizio. Gli ID backup ricavati dal nome del computer di origine vengono ricavati dal nome di ciascun computer. Vedi [installer/DEPLOYMENT.md](installer/DEPLOYMENT.md) |
| `KEEP_CONFIG` | `1` | Solo disinstallazione: `0` = elimina anche la cartella di stato `%ProgramData%\Salvanza` (quella propria di una build con marchio, ad esempio `%ProgramData%\NimbusBackup`) |
| `INSTALLFOLDER` | `C:\Program Files\Salvanza` | Cartella di installazione (modificabile anche nell'interfaccia) |

Esegui con privilegi elevati (amministratore); codice di uscita `0` = successo, `3010` = successo + riavvio necessario. Gli MSI con marchio accettano esattamente le stesse opzioni.

## ✨ Funzionalità

### GUI
Le funzionalità principali sono elencate in [Novità della 2.1](#-new-in-21) e [Novità della 2.0](#-new-in-20). Inoltre:
- 19 lingue dell'interfaccia: francese, inglese, italiano, tedesco, polacco, spagnolo, bulgaro, ceco, greco, ungherese, lettone, lituano, olandese, portoghese, rumeno, slovacco, turco, ucraino e cinese
- **Backup una tantum** di cartelle o di dischi interi, e backup macchina salvati come `host` o come backup `vm` di Proxmox VE, con un'opzione di **copia forense** che legge anche lo spazio libero
- **Ripristino** con ricerca dei file (caratteri jolly, espressioni regolari, percorsi completi), ripristino selettivo e selezione per modello, ACL NTFS/POSIX, attributi estesi, permessi, proprietari (anche associati ad altri numeri di utente e di gruppo, come root su Unix) e date, ciascuno a sé, cosa può sostituire un file esistente, stream di dati alternativi, date di creazione di Windows e una verifica facoltativa
- **Gestisci** i backup su un server: note, protezione, rimozione di snapshot e gruppi, prune con anteprima, namespace, garbage collection e task del server
- **Pausa, Riprendi e Ferma** per un backup in corso, anche dall'area di notifica su Windows e per le esecuzioni del servizio in background
- Scheda di avanzamento in tempo reale (fine prevista, file elaborati, velocità di upload, dati trasferiti, rapporto di compressione), **Report**, un **Registro messaggi** e **Visualizza registri completi**
- Notifiche via email, azioni prima e dopo il backup, clonazione dei set di backup, esportazione e importazione delle impostazioni
- Più server PBS, con pinning dell'impronta del certificato (fiducia al primo utilizzo), accesso con token API o con utente e password
- Cinque temi di colori e un colore personalizzato, scelti da ciascun utente (nell'app senza marchio; un'app con marchio mantiene i colori del suo marchio)
- Un tema « Scuro » che rende scura tutta l'app e una dimensione « Compatta » con testo più piccolo e meno spazio per gli schermi piccoli, scelti da ciascun utente

### Riga di comando: `salvanza-cli`
- `salvanza-cli backup-folder`: backup di cartelle (pxar) con deduplicazione e `-change-detection-mode legacy|data|metadata`
- `salvanza-cli backup-disk`: backup a caldo di dischi interi di macchine Windows (VSS) e Linux (elastio-snap/dattobd) (fidx, incrementali, spazio libero saltato salvo con `-readfreespace`, `-type vm` per un backup Proxmox VE, `-skippartition <disk>:<number>` per escludere una partizione)
- `salvanza-cli attach-nbd`: server NBD per ripristinare i backup di dischi (Linux)
- `salvanza-cli restore`, `list`, `snapshot`, `catalog dump`, `group`, `prune`, `garbage-collect`, `change-owner`, `namespace`, `status`, `task` e `key`: i comandi del client ufficiale, con i suoi nomi e argomenti, più `-owner`, `-map-uid` e `-map-gid` in `restore`
- `salvanza-cli tui`: la finestra in modalità testo, l'app in un terminale ([più avanti](#text-mode-window-salvanza-cli-tui))
- `salvanza-cli version` stampa la versione, `salvanza-cli help` elenca i sottocomandi e `salvanza-cli <command> -help` elenca le opzioni di un sottocomando
- Il programma del servizio, `salvanza-svc` (`salvanza-svc.exe` su Windows; su Linux anche l'app, `salvanza-gui`): `-list-sets`, `-undelete` e `-rollback` per i set di backup definiti nella GUI

`backup-folder`, `backup-disk` e `attach-nbd` accettano `-keyfile` e `-keyfile-passphrase` per gli snapshot cifrati. I nomi precedenti degli strumenti, `proxmoxbackup-directory`, `proxmoxbackup-machine` e `proxmoxbackup-nbd` (e `pbsdirectorybackup`, `pbsmachinebackup`, `pbsnbd`), eseguono ancora gli stessi sottocomandi con le stesse opzioni, quindi gli script esistenti continuano a funzionare. Riferimento completo: [manuale della riga di comando](docs/manual/CLI.md).

<a id="text-mode-window-salvanza-cli-tui"></a>
### Finestra in modalità testo: `salvanza-cli tui`

L'app in un terminale, per server, sessioni SSH e computer senza desktop: esegui `salvanza-cli tui` (aggiungi `-demo` per darti un'occhiata con dati inventati e senza servizio). Funziona tramite il servizio in background, come l'app, quindi richiede i diritti di amministratore (root su Linux).

- **Set di backup** per cartelle e per dischi interi (un selettore dei dischi che può escludere partizioni), backup una tantum, ed esecuzione, pausa, arresto, abilitazione e modifica
- **Ripristino**, anche dei backup cifrati e dei file all'interno dei backup di immagini disco, con la ricerca di un file in tutti gli snapshot di un server (`/`) e tutte le opzioni di ripristino (ogni dettaglio a sé, cosa può sostituire ciò che c'è, selezione per modello, sul posto, proprietari e verifica), **Recupero** e **Rollback** con Annulla
- **Server** (test, pinning dell'impronta del certificato; il test dice cosa può fare l'account sul datastore) e **chiavi di cifratura** (strumenti per le chiavi: chiave master, backup solo firmati, nuova passphrase), accessi alle condivisioni di rete, preferenze, ed esportazione e importazione delle impostazioni
- **Gestisci** (schermata 0): i backup su un server, con note, protezione, rimozione, prune, namespace, garbage collection e task
- Cronologia, Registro messaggi, report e file di log
- Ctrl+Q, Ctrl+G e Ctrl+S funzionano ovunque, come in nano, e i tasti freccia passano da una schermata all'altra. Si adatta ai terminali a 8, 16, 256 colori e true colour, compresa la console testuale di Linux

La stampa di una chiave su carta resta nell'app, e rimettere un'intera immagine disco su un disco si fa con il [ripristino bare-metal](docs/manual/BMR.md). Ogni schermata e ogni tasto sono nel [manuale della finestra in modalità testo](docs/manual/TUI.md).

<table>
<tr>
<td width="33%">

[<img src="docs/screenshots/tui-dashboard.png" width="280">](docs/screenshots/tui-dashboard.png)
**Dashboard**: i set di backup, i backup in corso e le ultime esecuzioni

</td>
<td width="33%">

[<img src="docs/screenshots/tui-disk-picker.png" width="280">](docs/screenshots/tui-disk-picker.png)
**Immagini disco**: scegli i dischi ed escludi le partizioni

</td>
<td width="33%">

[<img src="docs/screenshots/tui-restore.png" width="280">](docs/screenshots/tui-restore.png)
**Ripristino**: scegli dove vanno i file e quali dettagli tornano, oppure cerca in tutti gli snapshot con /

</td>
</tr>
<tr>
<td width="33%">

[<img src="docs/screenshots/tui-undelete.png" width="280">](docs/screenshots/tui-undelete.png)
**Recupero**: i file presenti nei backup che sono spariti dal disco

</td>
<td width="33%">

[<img src="docs/screenshots/tui-rollback.png" width="280">](docs/screenshots/tui-rollback.png)
**Rollback**: mostra cosa cambierebbe, poi attende la tua risposta

</td>
<td width="33%">

[<img src="docs/screenshots/tui-servers-encryption.png" width="280">](docs/screenshots/tui-servers-encryption.png)
**Server e chiavi di cifratura**: genera, importa e ispeziona una chiave

</td>
</tr>
</table>

### 📸 Schermate

<table>
<tr>
<td width="33%">

[<img src="docs/screenshots/gui-backup-sets.png" width="280">](docs/screenshots/gui-backup-sets.png)
**Set di backup**: job con nome, con badge di pianificazione e di tipo, ed Esegui ora su ciascuno

</td>
<td width="33%">

[<img src="docs/screenshots/gui-backup-progress.png" width="280">](docs/screenshots/gui-backup-progress.png)
**Avanzamento del backup**: velocità, fine prevista, chunk nuovi e riutilizzati

</td>
<td width="33%">

[<img src="docs/screenshots/gui-restore.png" width="280">](docs/screenshots/gui-restore.png)
**Ripristino**: scegli cosa ripristinare (ACL, flussi, attributi, proprietari, date) e cosa può sostituire i file esistenti

</td>
</tr>
<tr>
<td width="33%">

[<img src="docs/screenshots/gui-schedule-tab.png" width="280">](docs/screenshots/gui-schedule-tab.png)
**Quando eseguire**: gli attivatori del set, con le prossime 3 esecuzioni di ogni pianificazione

</td>
<td width="33%">

[<img src="docs/screenshots/backup-set-as-vm.png" width="280">](docs/screenshots/backup-set-as-vm.png)
**Backup come VM Proxmox VE**: l'ID backup di PBS viene mostrato mentre scrivi

</td>
<td width="33%">

[<img src="docs/screenshots/gui-reports.png" width="280">](docs/screenshots/gui-reports.png)
**Report**: storico completo delle esecuzioni con un pannello di dettaglio

</td>
</tr>
<tr>
<td width="33%">

[<img src="docs/screenshots/gui-machine-partitions.png" width="280">](docs/screenshots/gui-machine-partitions.png)
**Set macchina**: spunta sotto ogni disco le partizioni di cui eseguire il backup

</td>
<td width="33%">

[<img src="docs/screenshots/gui-themes.png" width="280">](docs/screenshots/gui-themes.png)
**Temi**: sei temi di colore, scelti da ciascun utente

</td>
<td width="33%">

[<img src="docs/screenshots/gui-languages.png" width="280">](docs/screenshots/gui-languages.png)
**Lingue**: 19, qui francese, tedesco, italiano, spagnolo, polacco e ucraino

</td>
</tr>
<tr>
<td width="33%">

[<img src="docs/screenshots/gui-undelete.png" width="280">](docs/screenshots/gui-undelete.png)
**Recupero**: trova i file spariti dal disco dagli ultimi backup e li rimette al loro posto

</td>
<td width="33%">

[<img src="docs/screenshots/gui-rollback.png" width="280">](docs/screenshots/gui-rollback.png)
**Rollback**: mostra cosa cambierebbe prima di riportare le cartelle di un set a un backup precedente

</td>
<td width="33%">

[<img src="docs/screenshots/gui-set-editor-nav.png" width="280">](docs/screenshots/gui-set-editor-nav.png)
**Editor dei set di backup**: Indietro e Avanti tra le schede; un nuovo set salta i file invariati e rilegge tutti i file ogni 30 esecuzioni

</td>
</tr>
</table>

### Esclusioni di sistema intelligenti (backup di cartelle)
I backup di cartelle escludono da soli questi elementi:

**Cartelle di sistema:** `System Volume Information` (archivio VSS, può superare i 100 GB) e `$RECYCLE.BIN` ovunque si trovino; `Recovery` solo nella radice di un'unità; `.pbs-rollback` (la cartella di sicurezza di Rollback).
**File di sistema:** `pagefile.sys`, `hiberfil.sys`, `swapfile.sys` e `DumpStack.log.tmp`.

**Perché è importante:** un'unità può mostrare 1,03 TB occupati mentre i file reali sono ~141 GB. Senza esclusioni il backup includerebbe gli snapshot VSS (spazio e tempo sprecati); con le esclusioni, la dimensione corrisponde ai dati reali.

**Consiglio:** usa un backup di **cartelle** per i backup a livello di file; usa un backup **macchina** in un set di backup separato per il ripristino bare-metal e il P2V (un'immagine del disco intero, in cui lo spazio libero e i file di paging e di ibernazione entrano come zeri).

### Sicurezza e qualità
- La cartella delle impostazioni del servizio è accessibile solo a SYSTEM e agli amministratori (Windows) o solo a root (Linux); la sua API locale è in ascolto su 127.0.0.1 e richiede un token, sostituito a ogni avvio e ogni 24 ore
- L'app non invia nulla a quell'API finché non ha verificato che a rispondere sia il servizio stesso (il processo del servizio su Windows, un socket di proprietà di root su Linux)
- Su Windows, i token e le password PBS in `config.json` sono cifrati per il computer (DPAPI)
- Validazione degli input, sanificazione delle credenziali, prevenzione del path traversal, nuovi tentativi con backoff esponenziale
- Test unitari in ogni modulo, più test dal vivo facoltativi e test end-to-end su un PBS reale

## 🔐 Cifratura lato client

Gli snapshot possono essere cifrati prima di lasciare la macchina, usando un file di chiave di Proxmox Backup Server (il formato scritto da `proxmox-backup-client key create`, quindi le chiavi sono intercambiabili con il client ufficiale). Ogni chunk è cifrato con AES-256-GCM e il manifest è firmato. Il server PBS non vede mai la chiave.

**GUI:** apri **Preferenze > Informazioni account**, modifica un server e usa la sua scheda **Cifratura**. Con **Importa...** carichi una chiave che hai già (una copia del file di chiave, oppure una chiave su carta letta con la fotocamera, da una scansione o una foto, o digitata) e con **Genera...** ne crei una nuova. La scheda mostra l'impronta della chiave. **Salva una copia…** e **Stampa una chiave su carta…** (con un codice QR) permettono di conservarne una copia lontano dal computer. I report indicano se ogni backup era cifrato. **Senza il file di chiave uno snapshot non può essere ripristinato: conservane una copia in un luogo sicuro, lontano da questa macchina.**

**Chiavi protette da passphrase (scrypt o PBKDF2):** **Chiedimela** tiene la passphrase in memoria per una sessione dell'app; **Ricorda su questo computer** la memorizza come il token PBS ed è la scelta giusta per le pianificazioni e il servizio in background. **Cambia la passphrase...** assegna a una chiave di questo tipo una nuova passphrase senza cambiare la chiave.

**Chiave master e solo firma:** con una chiave pubblica master, ogni backup salva anche una copia della chiave di cifratura bloccata con essa, così una chiave persa può essere recuperata da qualsiasi snapshot con la metà privata della chiave master (**Crea chiave master...**, **Usa un file di chiave pubblica master...** e **Recupera una chiave persa con la chiave master...** nella scheda Cifratura, `salvanza-cli key` da riga di comando). **Firma solo i backup** salva i dati non cifrati e firma ogni snapshot con la chiave (`-crypt-mode sign-only`). La finestra in modalità testo ha le stesse funzioni nei suoi **Strumenti per le chiavi**.

**Riga di comando:**
```shell
salvanza-cli backup-folder -baseurl ... -backupdir "C:\data" -datastore store -keyfile "C:\keys\pbs-key.json" -keyfile-passphrase "..."
```
`-keyfile-passphrase` (o `PBS_ENCRYPTION_PASSWORD`) serve solo per una chiave protetta, e se manca la passphrase viene richiesta. `salvanza-cli backup-disk` e `salvanza-cli attach-nbd` accettano le stesse opzioni. `attach-nbd` verifica la chiave rispetto allo snapshot prima di toccare il dispositivo NBD, quindi una chiave sbagliata fallisce subito.

**Ripristino bare-metal:** la ISO di ripristino chiede la chiave (nessuna, un file di chiave su una chiavetta USB o un percorso digitato) e la passphrase di una chiave protetta. La chiave non viene mai scritta nella ISO.

Il ripristino di uno snapshot cifrato richiede lo stesso file di chiave; se va perso non c'è modo di recuperarlo, a meno che ai backup sia stata assegnata una chiave master.

## Backup di cartelle più veloci: rilevamento delle modifiche

Nella modalità predefinita Classico ogni backup di cartella legge ogni file, quindi un'esecuzione dura quanto la lettura dell'intera cartella anche quando non è cambiato nulla. I set di backup e `salvanza-cli backup-folder` possono invece usare le modalità di rilevamento delle modifiche del `proxmox-backup-client` ufficiale:

| Modalità | Legge | Salvato come |
|---|---|---|
| **Classico** (Legacy, predefinito) | ogni file | un `<name>.pxar.didx` per cartella |
| **Dati** (Data) | ogni file | un archivio diviso: `<name>.mpxar.didx` (metadati) + `<name>.ppxar.didx` (contenuto dei file) |
| **Metadati** (Metadata) | solo i file nuovi e modificati | lo stesso archivio diviso; i file la cui dimensione, data di modifica (al nanosecondo), modalità e proprietario coincidono con il backup precedente vengono presi da esso senza essere letti |

In modalità **Metadati** la prima esecuzione legge tutto; le esecuzioni successive leggono solo ciò che è cambiato. Un file modificato in modo da mantenere dimensione e data di modifica non viene rilevato, ed è per questo che un set può anche **rileggere tutti i file ogni N esecuzioni**. Dai a ogni set di backup il proprio ID backup: la modalità Metadati confronta con lo snapshot più recente del gruppo di backup. Da riga di comando usa `-change-detection-mode`.

**Prima di passare un set a Dati o Metadati,** aggiorna alla 2.0 tutte le macchine da cui esegui i ripristini: le versioni precedenti mostrano le cartelle di un archivio diviso senza i loro file. Vedi la [sezione 7 del manuale della GUI](docs/manual/GUI.md#7-incremental-folder-backups-change-detection).

<a id="-physical-machines-into-virtual-machines-p2v"></a>
## 🔄 Da macchine fisiche a macchine virtuali (P2V)

Il backup macchina di un PC o di un server fisico può diventare una macchina virtuale Proxmox VE, in due modi:

1. **Ripristinarlo in Proxmox VE.** Imposta il set di backup (o il backup una tantum) su **Backup come: Macchina virtuale Proxmox VE**. Il backup viene salvato come `vm/<number>`, quindi Proxmox VE lo elenca insieme agli altri backup di VM e lo ripristina come VM (un disco SATA; aggiungi una scheda di rete prima di avviarla).
2. **Ripristinarlo con la ISO di ripristino in una VM vuota** con lo stesso firmware della macchina originale, un disco SATA almeno altrettanto grande e una scheda di rete Intel E1000. Funziona allo stesso modo per i backup `host` e `vm`, e lo stesso backup si può comunque ripristinare anche su bare metal.

I percorsi testati comprendono Windows 10 e Windows Server (UEFI/GPT), desktop Linux (UEFI/GPT e BIOS/MBR) e un backup Linux cifrato con la chiave su una chiavetta USB. Il [manuale del ripristino bare-metal](docs/manual/BMR.md#7-restoring-onto-different-hardware-p2v-and-replacement-machines) contiene la tabella completa, le scelte del firmware, i driver e le istruzioni passo per passo.

## 🤝 Compatibile con il client ufficiale di Proxmox, in entrambe le direzioni

Verificato con `proxmox-backup-client` 3.4.9 e PBS 4.2:

- **Gli snapshot Classico, Dati e Metadati creati da questo client si ripristinano byte per byte identici con il client ufficiale**, sia dalla GUI sia da riga di comando, creati su Windows o su Linux, e il browser dei file di PBS 4.2 li apre.
- **Gli snapshot Classico, Dati e Metadati creati dal client ufficiale si ripristinano byte per byte identici con questo client**, completamente o in modo selettivo.
- Stesso formato di archivio diviso (pxar versione 2), stesse modalità di rilevamento delle modifiche, stesso formato del file di chiave di cifratura, stesse variabili d'ambiente in stile `PBS_REPOSITORY`.

I tuoi backup non sono mai vincolati a questo client. Due aggiunte accompagnano gli archivi standard, e il client ufficiale ripristina normalmente i file anche senza di esse:

- `.proxmox_backup_client_meta.json`, nella radice di uno snapshot di cartella, registra il percorso originale. Il client ufficiale lo ripristina come un normale file.
- `proxmox-client-acls.json.gz.blob`, salvato con ogni snapshot di cartella, registra ciò che l'archivio non può contenere su Windows (permessi NTFS, attributi, date di creazione, stream di dati alternativi e attributi estesi), l'etichetta SELinux di Linux, le ACL, i flag e le date di nascita di macOS, e i dettagli dei BSD e di Solaris che l'archivio non può contenere. Il client ufficiale e l'interfaccia web di PBS lo ignorano; il ripristino di questo client li rimette al loro posto.

Su Linux il client ufficiale conserva le ACL POSIX, gli attributi estesi, le capability dei file, gli attributi dei file, gli ID di progetto delle quote, gli hard link, i FIFO, i socket e i nodi di dispositivo all'interno dell'archivio stesso. Dalla versione 2.1 questo client li scrive e li legge allo stesso modo, quindi passano da un client all'altro in entrambe le direzioni (provato con `proxmox-backup-client` 4.2.8). Anche gli attributi estesi e le ACL POSIX di macOS, FreeBSD, NetBSD, Solaris e illumos sono nell'archivio. Vedi [Sistemi supportati](docs/COMPATIBILITY.md).

## Backup a caldo dell'intera macchina

`salvanza-cli backup-disk` (e i backup macchina della GUI) eseguono il backup di un sistema Windows 10/11 o Windows Server completo, o di una macchina Linux, senza alcun fermo.

La sintassi del comando è in gran parte la stessa dei backup di cartelle, salvo che `-backupdir` è sostituito da `-backupdev` (da ripetere per più dischi). Ad esempio:

`salvanza-cli backup-disk -authid yourapikey -backupdev \\.\PhysicalDrive0 -baseurl https://yourpbs:8007 -certfingerprint xx:xx:xx... -datastore zfs -secret L4m3r -backup-id testfull1`

Il comando qui sopra esamina il disco 0, rileva tutte le partizioni montate, ne crea uno snapshot VSS e poi crea un'immagine di backup avviabile dell'intero disco in formato fidx. Lo spazio libero e i file di paging e di ibernazione entrano nell'immagine come zeri senza essere letti (su Linux anche lo spazio libero di ext2/3/4 e XFS); `-readfreespace` legge invece tutto, per una copia forense. Un settore che non si può leggere entra nell'immagine come zeri, e l'esecuzione indica dove. Aggiungi `-type vm` (con un `-backup-id` numerico) per salvare il backup come backup di VM Proxmox VE ([P2V](#-physical-machines-into-virtual-machines-p2v)).

Il backup successivo è incrementale. Il calcolo degli hash è parallelizzato, quindi si possono raggiungere velocità di 1 GB/s.

Per escludere una partizione, ad esempio una libreria di giochi o una partizione di dati già coperta da un backup di cartelle, aggiungi `-skippartition <disk>:<number>` (da ripetere per più partizioni), come `-skippartition \\.\PhysicalDrive0:4` o `-skippartition /dev/sda:3`. La partizione non viene letta né inclusa nello snapshot ed entra nell'immagine come zeri: la tabella delle partizioni viene mantenuta, quindi un ripristino restituisce la partizione al suo posto e con la sua dimensione, vuota e non formattata. Nella GUI, togli la spunta dalla partizione sotto il suo disco nel set di backup.

### Prerequisiti per il backup macchina su Linux (equivalente di VSS)

Il backup macchina su Windows usa VSS. Linux non ha VSS, quindi il backup macchina di un host Linux in funzione crea uno snapshot puntuale di ogni partizione montata con un modulo del kernel: `elastio-snap` (il fork mantenuto, [`Axcient/elastio-snap`](https://github.com/Axcient/elastio-snap)) oppure `dattobd`.

Servono due cose, altrimenti un backup macchina Linux si rifiuta di partire:

1. **Il modulo del kernel deve essere installato e caricato.** Installalo tramite DKMS, così viene ricompilato dopo ogni aggiornamento del kernel, e fallo caricare a ogni avvio. La sezione [Snapshot su Linux: installare elastio-snap o dattobd](docs/manual/GUI.md#linux-snapshots-installing-elastio-snap-or-dattobd) del manuale della GUI contiene passaggi testati per Debian, Ubuntu, Mint e Fedora, oltre a Secure Boot e alle verifiche. Sul kernel 7 (Fedora 44 dopo i suoi aggiornamenti) nessuno dei due moduli si compila così come è pubblicato; lo script del progetto `packaging/linux/elastio-snap/install-elastio-snap.sh` compila elastio-snap con una patch che risolve il problema. Nessuno dei due moduli può fare lo snapshot di **btrfs**, il file system predefinito di Fedora: le partizioni e le cartelle su btrfs richiedono gli snapshot disattivati (vedi sotto).

2. **Il backup deve essere eseguito come root.** L'interfaccia di controllo del modulo è riservata a root, e lo snapshot viene rifiutato a un utente normale. Il servizio in background viene eseguito come root; senza di esso, usa **Riavvia come amministratore** nell'app, oppure esegui `salvanza-cli backup-disk` con `sudo`. Un backup di cartelle richiede entrambe le cose solo quando ne viene fatto anche lo snapshot (**Usa VSS** spuntato in un set di backup; da riga di comando, a meno che non sia indicato `-novss`). Un backup che non riesce a creare il proprio snapshot dice perché: non è root, nessun modulo caricato, oppure un file system di cui i moduli non possono fare lo snapshot.

Nella GUI, un set di backup macchina Linux può togliere la spunta da **Usa snapshot** e leggere i dischi a caldo, ma solo con la seconda casella spuntata ("Esegui senza snapshot: accetto che il backup possa essere incoerente"). Senza di essa, ogni esecuzione si ferma e ne spiega il motivo. Le partizioni non montate vengono lette direttamente.

### Ripristino di file da un backup di disco

La pagina Ripristino della GUI apre un backup macchina come un backup di cartelle: ogni volume dell'immagine (NTFS, FAT, exFAT, ext2/3/4 o XFS) è una cartella che puoi sfogliare e da cui puoi ripristinare. Non viene montato nulla.

Su Linux puoi anche collegare un backup di disco come dispositivo a blocchi con `salvanza-cli attach-nbd`. Esegui prima `modprobe nbd max_part=0`: con `max_part != 0` il kernel può entrare in un ciclo infinito mentre sonda le partizioni.

`attach-nbd` collega qualsiasi backup di disco fisso, che sia un backup di VM o di host (quindi funziona anche per i backup di Proxmox VE). Ad esempio:

`sudo salvanza-cli attach-nbd -authid 'apikey' -baseurl https://yourpbs:8007 -secret 'yoursecret' -certfingerprint 'aa:...:xx' -datastore test -namespace test1 -path "vm/107/2025-08-02T23:13:01Z/drive-virtio0.img.fidx"`

Se ometti `-path`, un'interfaccia testuale ti permette di selezionare il file fidx; `-list` invece stampa tutte le immagini.

> Non usarlo su una macchina che esegue qualcosa di importante: un file system corrotto può mandare in crash il sistema operativo, ed è per questo che Proxmox VE usa un'istanza QEMU per questa operazione.

Smonta tutto ciò che si trova sul disco nbd prima di fermare `salvanza-cli attach-nbd`, altrimenti è probabile che la partizione resti occupata. Se ricevi un errore `Device or resource busy`, forza la disconnessione con `nbd-client -d /dev/nbd0`, oppure riavvia.

### Ripristino su una macchina fisica o su una VM

Usa la [ISO di ripristino bare-metal](#-bare-metal-restore-iso), su bare metal o in una macchina virtuale vuota. Il [manuale del ripristino bare-metal](docs/manual/BMR.md) la descrive passo per passo.

## Utilizzo: backup di directory

Il riferimento completo, con esempi per Windows e Linux, codici di uscita e pianificazione, è nel **[manuale della riga di comando](docs/manual/CLI.md)**. Un comando tipico:

```shell
salvanza-cli backup-folder -baseurl "https://yourpbshost:8007" -certfingerprint pbsfingerprint -authid "user@realm!apiid" -secret "apisecret" -backupdir "C:\path\to\backup" -datastore "datastorename"
```

```
salvanza-cli backup-folder
  -baseurl string            PBS URL, example: https://192.168.1.10:8007
  -certfingerprint string    Certificate fingerprint (asked for interactively when omitted)
  -authid string             API token ID (user@realm!token)
  -secret string             API token secret
  -pbsusername string        PBS user for ticket login (with -pbspassword; overrides -authid/-secret)
  -pbspassword string        Password for -pbsusername (asked for when omitted)
  -datastore string          Datastore name
  -namespace string          Namespace (optional)
  -backup-id string          Backup ID (default: the hostname)
  -backupdir string          Source directory, must not be a symlink; repeat for several
  -change-detection-mode     legacy (default), data or metadata
  -exclude string            Leave out files and folders matching the pattern; repeat for several
  -exclude-style string      default, or official to read -exclude as proxmox-backup-client does
  -all-file-systems, -include-dev string
                             Linux: also back up file systems mounted inside the folder
  -skip-lost-and-found, -skip-nodump
                             Leave out lost+found; Linux: leave out files marked no dump
  -dry-run                   Say what would be backed up, without connecting
  -novss                     Do not snapshot the source (VSS on Windows, elastio-snap/dattobd on Linux)
  -keyfile string            PBS encryption key file
  -keyfile-passphrase string Passphrase for a protected key (asked for when omitted)
  -crypt-mode string         encrypt (default with a key), sign-only or none
  -master-pubkey-file string RSA master public key: also store the key in each snapshot, locked with it
  -no-mtime                  Record 1970-01-01 as every file and folder time (see below)
  -backupstream string       Back up standard input as <name>.didx instead of a directory
  -pxarout string            Also write the archive to a local file (debugging)
  -mail-host, -mail-port, -mail-username, -mail-password, -mail-insecure,
  -mail-from, -mail-to, -mail-subject-template, -mail-body-template, -mail-on
                             Email report (optional)
  -config string             JSON config file; flags given on the command line override it
```

Vengono lette anche le variabili d'ambiente `PBS_REPOSITORY`, `PBS_SERVER`, `PBS_PORT`, `PBS_DATASTORE`, `PBS_AUTH_ID`, `PBS_PASSWORD` e `PBS_FINGERPRINT` del client ufficiale.

Per la configurazione JSON vedi [config.json.example](config.json.example); compila solo i campi che ti servono.

### Più directory in un'unica esecuzione

Ripeti `-backupdir` per eseguire il backup di più directory con un solo comando:

```shell
salvanza-cli backup-folder -baseurl "https://yourpbshost:8007" -certfingerprint pbsfingerprint -authid "user@realm!apiid" -secret "apisecret" -datastore "datastorename" -backupdir "C:\Data" -backupdir "D:\Photos"
```

Il backup di ogni directory viene salvato in un proprio gruppo di backup, con l'ID backup `<backup-id>_<path>` (`-backup-id` ha come valore predefinito il nome host). Conservazione, pruning e ripristino trattano quindi ogni directory come una serie indipendente. Una directory che fallisce non ferma le altre, e il codice di uscita segnala l'errore. `-pxarout` non può essere combinato con più directory, e due directory che finirebbero con lo stesso ID backup vengono rifiutate prima che venga caricato qualsiasi dato.

In un file di configurazione JSON usa `"backupdirs": ["C:\\Data", "D:\\Photos"]`. Il campo singolo `"backupdir"` continua a funzionare e può essere combinato con `"backupdirs"`. La cifratura funziona come per una singola directory: la chiave viene letta una volta, e il gruppo di backup di ogni directory viene cifrato con essa.

### Escludere le date dall'archivio

La data di modifica di ogni file e cartella fa parte dell'archivio, quindi una data che cambia modifica i byte dell'archivio, e i chunk attorno a quella voce vengono caricati di nuovo anche se al loro interno non è cambiato nulla. Per la maggior parte dei dati è il compromesso giusto. Alcuni alberi, però, continuano a toccare le proprie cartelle mentre i file restano uguali: un archivio che organizza i dati in cartelle con nomi di hash (`aa/bb/<rest of the hash>`) può finire per caricare di nuovo gran parte dell'archivio a ogni esecuzione solo per questo motivo.

`-no-mtime` (`"no-mtime": true` in un file di configurazione JSON) registra invece 1970-01-01 come data di ogni file e cartella, così solo le vere modifiche di contenuto costano nuovi chunk. Le date reali non vengono conservate da nessuna parte: un ripristino data ogni elemento al 1970-01-01. Con `-change-detection-mode metadata` ogni file viene letto, come in modalità `data`. L'opzione è disattivata per impostazione predefinita; usala per una sorgente in cui le date non contano.

### Modelli per le email

Funziona anche un relay che non richiede autenticazione (spesso sulla porta 25): ometti nome utente e password. Il mittente può includere un nome (`Backups <backup@example.com>`).

Per l'oggetto e il corpo delle email si usa il [motore di template di Go](https://pkg.go.dev/text/template); consulta la sua documentazione per la sintassi. Sono disponibili queste variabili:

- `.NewChunks`: numero di nuovi chunk creati
- `.ReusedChunks`: numero di chunk riutilizzati
- `.Datastore`: nome del datastore
- `.Error`: l'eventuale errore (`.ErrorStr` lo fornisce come testo, vuoto se non ce n'è)
- `.ReadErrors`: i file o le cartelle che non è stato possibile leggere; `.ReadErrorCount` indica quanti sono
- `.Hostname`: nome host della macchina
- `.StartTime`: ora di inizio del backup
- `.EndTime`: ora di fine del backup
- `.Duration`: durata del backup
- `.FromattedDuration`: durata formattata del backup (il nome è scritto così nel codice)
- `.Success`: vero quando il backup è terminato senza errori e senza nulla di illeggibile
- `.Partial`: vero quando uno snapshot è stato salvato ma alcuni file non è stato possibile leggerli
- `.Status`: `Success`, `Partial` o `Failed`

## Backup di stream

Esegue il backup di uno stream invece che di un archivio pxar. Ad esempio:

```
mysqldump yourdatabase | salvanza-cli backup-folder -backupstream yourdatabase.sql [other options]
```

Usa il chunking buzhash per deduplicare lo stream stesso, ad esempio un archivio tar o un dump SQL.

## Problemi noti

Con l'antimalware di Windows Defender attivo, un backup può rallentare fino a circa il 25% della velocità raggiungibile.

Su Windows `salvanza-cli backup-folder` e `backup-disk` acquisiscono un lock di processo: un secondo backup avviato mentre uno è in corso stampa "Another backup job is running" ed esce con codice 2. Su Linux questo lock non c'è, quindi non pianificare due esecuzioni da riga di comando nello stesso momento. (La GUI e il servizio in background eseguono più backup contemporaneamente in sicurezza, vedi [Più backup contemporaneamente](docs/manual/GUI.md#67-several-backups-at-once).)

## 📋 Prerequisiti

- Windows 10/11 o Windows Server (64 bit); diritti di amministratore per l'installazione e per connettere l'app al servizio in background
- oppure Linux: i pacchetti sono per Debian, Ubuntu, Mint, Fedora e Arch; la GUI richiede il runtime WebKitGTK e polkit; i backup macchina coerenti richiedono il modulo del kernel elastio-snap o dattobd e root
- Accesso di rete a un Proxmox Backup Server
- Per il P2V: Proxmox VE con il datastore PBS aggiunto come storage, oppure qualsiasi hypervisor in grado di avviare la ISO di ripristino

## 🔨 Compilazione dai sorgenti

**[BUILD.md](BUILD.md)** contiene le istruzioni complete: la GUI e il servizio in background, gli strumenti da riga di comando, l'MSI e i pacchetti Linux. In breve, con Go 1.25 o successivo e la CLI Wails v2.13:

```bash
cd gui
wails build                                                       # the app, gui/build/bin/salvanza-gui.exe
go build -tags service -o build/bin/salvanza-svc.exe              # the background service
cd ../cli
GOWORK=off go build -o ../gui/build/bin/salvanza-cli.exe .        # the command line
```

```bash
make cli          # salvanza-cli, in dist/
make deb          # .deb
make pkgfedora    # .rpm (in Docker)
make pkgarch      # Arch package (on Arch)
make msi          # Windows MSIs on Linux (Docker + Wine + WiX), one per brand
make clonezilla   # the bare-metal restore ISO, dist/Salvanza-BMR-<version>-x64.iso
make msi-win7     # optional: the Windows 7 MSIs (go-legacy-win7), <Brand>-<version>-windows7-x64.msi
make msi-win7-x86 # optional: the 32-bit Windows MSIs, <Brand>-<version>-windows7-x86.msi
make clonezilla-x86  # optional: the 32-bit ISO, dist/Salvanza-BMR-<version>-x86.iso
```

Il frontend compilato (`gui/frontend/dist`) è incluso nel repository, quindi Node.js serve solo per modificare il frontend (`npm install` e `npm run build` in `gui/frontend`, oppure `wails dev` per il ricaricamento a caldo). Test: `make test`.

## 🔧 Uso avanzato e guide

### Multi-PBS (più server PBS)

Configura più server PBS e scegli la destinazione per ogni set di backup o backup una tantum (ad es. `C:\Users` ogni giorno verso un PBS veloce su SSD, `D:\` ogni settimana verso un PBS per grandi volumi di dati, più un server di disaster recovery).

- **[Guida utente](MULTI_PBS_USER_GUIDE.md)**: aggiunta e test dei server, server predefinito, scelta di un server per ogni backup, FAQ e risoluzione dei problemi.
- **[Guida all'implementazione](MULTI_PBS_GUIDE.md)**: modello dei dati, migrazione automatica da una configurazione con un solo PBS, metodi del backend.

Una vecchia configurazione con un solo PBS viene migrata automaticamente a un server `default` al primo caricamento.

<a id="-bare-metal-restore-iso"></a>
### 💿 ISO di ripristino bare-metal

La ISO di ripristino, Salvanza-BMR, è una ISO standard di Clonezilla Live modificata con il binario `pbsnbd` (il codice di `salvanza-cli attach-nbd`, compilato a parte da `nbd/cmd/pbsnbd`), un `salvanza-cli` statico e tre voci di menu. Si avvia da CD, da chiavetta USB (scritta con `dd`, o da una chiavetta Ventoy), e su macchine UEFI o BIOS:

- **`ocs-pbs-bare-metal-restore`**: la prima voce del menu di avvio, quella predefinita, **PBS Bare Metal Restore**. Salta le domande di Clonezilla su lingua e tastiera e va direttamente dalle credenziali PBS a un ripristino completato: prima DHCP (la richiesta di un IP statico solo se fallisce), una chiave di cifratura da una chiavetta USB se il backup è cifrato, e un rilevamento del disco di destinazione che non propone mai la chiavetta da cui si è avviata. Ripristina allo stesso modo i backup Windows e Linux (il ripristino avviene a livello di blocco), su bare metal o in una VM vuota.
- **`ocs-pbs-full-computer-backup`**: la seconda voce del menu di avvio, **PBS Full Computer Backup Wizard**. Esegue il backup dei dischi del computer con `salvanza-cli backup-disk`, per i computer che non possono eseguire il client. Entrambe le procedure guidate condividono `pbs-server-details.sh`, che carica e salva i dati del server su una chiavetta USB.
- **`ocs-pbs-nbd`**: una voce **pbs-nbd** nel menu di selezione della modalità di Clonezilla. Chiede i dati di connessione a PBS e lo snapshot, lo collega a `/dev/nbd0`, poi passa alla normale procedura guidata di ripristino del disco di Clonezilla, che conduci tu manualmente.

```bash
./patch-clonezilla.sh \
  -o clonezilla-live-patched.iso \
  clonezilla-live-3.3.3-37-amd64.iso \
  ./build/pbsnbd \
  ./clonezilla-patch/ocs-pbs-nbd ./clonezilla-patch/ocs-pbs-bare-metal-restore
```

`make clonezilla` scarica la ISO standard, compila `pbsnbd` e fa lo stesso, scrivendo `dist/Salvanza-BMR-<version>-x64.iso`; `make clonezilla-x86` compila la ISO opzionale a 32 bit sull'ultima versione a 32 bit di Clonezilla. Tutti i dettagli (perché una ricostruzione completa della ISO invece di una sostituzione sul posto, prerequisiti, flusso dei menu, verifica) sono in **[PATCH-CLONEZILLA.md](PATCH-CLONEZILLA.md)**; il suo utilizzo, nel **[manuale del ripristino bare-metal](docs/manual/BMR.md)**.

### Compilare la GUI per Windows

**Windows nativo**: vedi **[BUILD.md](BUILD.md)** per la toolchain (Go e MinGW da Chocolatey, Wails) e i comandi per l'app, il servizio e l'MSI.

**Docker (per compilare su Linux).** `./build_gui_windows_docker.sh` compila l'app Windows, con il pieno supporto di WebView2, in un container `golang` usa e getta. Non compila il servizio in background né l'MSI.

### Changelog e documentazione interna

- **[CHANGELOG.md](CHANGELOG.md)**: storico delle modifiche per versione.
- **[TODO.md](TODO.md)**: roadmap aperta e idee.
- **[RELEASE_NOTES.md](RELEASE_NOTES.md)**: stato stabile del prodotto e build disponibili.
- **[installer/DEPLOYMENT.md](installer/DEPLOYMENT.md)**: distribuzione dell'MSI su molti computer.
- **[MSI_UNINSTALL_TEST.md](MSI_UNINSTALL_TEST.md)**: finestra di disinstallazione dell'MSI (mantenere o eliminare la configurazione) e il relativo piano di test.
- **[AGENTS.md](AGENTS.md)**: struttura del repository e convenzioni, per contributori e agenti di programmazione.

## 🌐 Supporto tecnico in Italia

Fermo restando che il progetto e **TUTTI** i suoi contributi resteranno per sempre pubblici e rilasciati con licenza GPLv3, il principale sponsor di questo progetto, e anche delle più recenti funzionalità di backup macchina, E.T.I. Srl ( https://etitech.net ), può fornire a chi ne ha bisogno supporto per i deployment Proxmox in generale e, in particolare, per gli strumenti di backup per Windows.

Non ci sarà mai un'edizione "community" distinta da un'edizione "enterprise": solo il supporto tecnico sarà un servizio indipendente.
Qualsiasi personalizzazione richiesta, anche se lo sviluppo potrà essere a pagamento, verrà rilasciata con licenza GPLv3 come l'intero progetto.

## 🖥️ Attribuzione della GUI

L'**app Salvanza** (in precedenza la Proxmox Backup Client GUI) è nata da **[RDEM Systems](https://www.rdem-systems.com/)** come **[Nimbus Backup GUI](https://nimbus.rdem-systems.com)**: RDEM Systems ha progettato e realizzato l'app originale e offre supporto commerciale per Nimbus Backup, la sua versione con marchio. **[mjb-is](https://github.com/mjb-is)** l'ha poi rielaborata ed estesa, ispirandosi al flusso di lavoro e allo stile di altri sistemi di backup, e quel lavoro è stato integrato in questo repository. L'intero codice, compresa la GUI e tutte le sue funzionalità, resta open source con licenza GPLv3.

## ⚠️ Avvertenza

Questo software è fornito "così com'è". Pur puntando all'affidabilità, decliniamo ogni responsabilità per la perdita o il danneggiamento di dati. Testa sempre i tuoi backup e verifica il ripristino prima di affidarti a essi in produzione. Nessun backup è affidabile finché non hai eseguito un ripristino da esso, quindi prova i tuoi ripristini, compreso un ripristino bare-metal.

Il software è ancora di qualità alpha e non ci assumiamo alcuna responsabilità per qualsiasi tipo di danno o perdita di dati, anche dei file sorgente.

Le segnalazioni di bug sono benvenute: apri una [issue](https://github.com/salvanza/salvanza_client/issues) indicando cosa hai fatto, cosa è successo e il registro (il Registro messaggi, oppure **Visualizza registri completi**).

## 📄 Licenza

GPLv3: vedi il file [LICENSE](LICENSE).

## 🏷️ Branding

Ogni contributore che abbia fornito **almeno 5 commit** che aggiungono funzionalità o correzioni ha il diritto di far aggiungere i propri dati di branding per uso commerciale.

Le uniche condizioni sono che l'azienda a cui rimanda il branding **non** svolga nessuna delle seguenti attività:

- Campagne di malware
- Attività che promuovono la guerra (vale per qualsiasi paese, compresi quelli occidentali)
- Truffe
- Furto di dati
- Traffico di minori
- Violenza
- Discriminazione
- Droga
- Qualsiasi attività generalmente riconosciuta come illegale

Se a uno dei contributori arriva un reclamo, cercheremo di metterci in contatto; se non viene fornita una spiegazione valida, **revocheremo immediatamente** quel beneficio.

La **licenza GPLv3 resta valida**, e sarai comunque libero di fare un fork del progetto e compilare i tuoi eseguibili.

## 🤝 Contribuire

I contributi sono benvenuti. Le pull request vanno sul branch `develop`: [CONTRIBUTING.md](CONTRIBUTING.md) spiega come, e cosa controllare prima. Ci piacerebbe in particolare un aiuto su:

1. Traduzioni dei README e dei manuali utente per la versione 2.0
2. Upload asincrono / multicore dei chunk (la compressione multicore è già implementata per il backup macchina)
3. Una patch lato Proxmox per aggiungere al formato pxar un altro tipo di voce contenente i descrittori di sicurezza di Windows
4. Test su più hardware, distribuzioni Linux e kernel, in particolare ripristini bare-metal
5. Qualsiasi idea interessante che ti venga in mente :)

## Informazioni sui contributori di Salvanza

I contributori di Salvanza (in precedenza i contributori di Proxmox Backup Client GO) sviluppano e mantengono questo progetto. Il software si basa sull'infrastruttura NTP/NTS e sugli [11 server NTS pubblici](https://github.com/jauderho/nts-servers) elencati nel riferimento della comunità.

---

**© 2024-2026 I contributori di Salvanza e RDEM Systems.**
