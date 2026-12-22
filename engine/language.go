package main

import "strings"

type language string

const polish language = "pl"

// The headless service also posts to the Hub when the graphical client is closed.
func hubLanguage(dataDir string) language {
	if uiSetting(dataDir, "language") == "pl" {
		return polish
	}
	return "en"
}

func (lang language) text(source string) string {
	if lang == polish || source == "" {
		return source
	}
	if translation, ok := englishText[source]; ok {
		return translation
	}
	for _, pair := range englishPrefixes {
		if rest, ok := strings.CutPrefix(source, pair[0]); ok {
			return pair[1] + rest
		}
	}
	return source
}

var englishPrefixes = [][2]string{
	{"Nie udało się zaszyfrować pliku: ", "Could not encrypt the file: "},
	{"Nie udało się uzyskać adresu wysyłania z Signal: ", "Could not get an upload address from Signal: "},
	{"Signal odrzucił przygotowanie załącznika: ", "Signal refused to prepare the attachment: "},
	{"Serwer załączników odrzucił przygotowanie pliku (HTTP ", "The attachment server refused to prepare the file (HTTP "},
	{"Serwer załączników odrzucił plik (HTTP ", "The attachment server rejected the file (HTTP "},
	{"Przerwano wysyłanie pliku: ", "File upload interrupted: "},
	{"Plik przekracza limit Signala (", "The file exceeds Signal's limit ("},
}

var englishText = map[string]string{
	"Nieprawidłowe hasło albo uszkodzona kopia SignalBerry.":                             "Incorrect password or damaged SignalBerry backup.",
	"Hasło kopii musi mieć od 8 do 128 znaków.":                                          "The backup password must be between 8 and 128 characters.",
	"Ta kopia należy do innego konta Signal.":                                            "This backup belongs to a different Signal account.",
	"Wybierz plik kopii w pamięci współdzielonej lub na karcie SD.":                      "Select a backup in shared storage or on the SD card.",
	"Nie udało się zapisać lub odczytać kopii. Sprawdź wolne miejsce i dostęp do pliku.": "Could not read or write the backup. Check free space and file access.",
	"Plik już istnieje. Wybierz inną nazwę kopii.":                                       "The file already exists. Choose a different backup name.",
	"Tworzenie lub odtwarzanie kopii już trwa.":                                          "A backup or restore is already in progress.",
	"Podaj 64-znakowy klucz odzyskiwania Signal.":                                        "Enter the 64-character Signal recovery key.",
	"Telefon główny nie udostępnił kluczy kopii Signal. Połącz urządzenie ponownie.":     "The primary phone did not provide the Signal backup keys. Link the device again.",
	"Wybierz plik main lub metadata z folderu kopii Signal.":                             "Select the main or metadata file from the Signal backup folder.",
	"Klucz odzyskiwania nie pasuje do kopii albo kopia jest uszkodzona.":                 "The recovery key does not match this backup or the backup is damaged.",
	"Oznacz jako przeczytane":                                                            "Mark as Read",
	"Oznacz jako nieprzeczytane":                                                         "Mark as Unread",
	"Anulowano wysyłanie filmu.":                                                         "Video sending cancelled.",
	"Nie udało się przygotować mniejszego filmu. Możesz wysłać go bez kompresji.":        "Could not prepare a smaller video. You can send it without compression.",
	"Awatar ma nieobsługiwany rozmiar.":                                                  "The avatar size is unsupported.",
	"BlackBerry nie ma trasy sieciowej do serwera Signal.":                               "BlackBerry cannot reach the Signal server.",
	"BlackBerry odmówił dostępu usługi SignalBerry do sieci.":                            "BlackBerry denied the SignalBerry service access to the network.",
	"Brak połączenia z Signalem.":                                                        "No connection to Signal.",
	"Cytowana wiadomość jest niedostępna.":                                               "The quoted message is unavailable.",
	"DNS telefonu nie może odnaleźć serwera Signal (chat.signal.org).":                   "The phone's DNS cannot find the Signal server (chat.signal.org).",
	"Film":                   "Video",
	"Film jest niedostępny.": "The video is unavailable.",
	"Film nie znajduje się w pamięci podręcznej.":                                                                   "The video is not in the cache.",
	"Klucz bezpieczeństwa kontaktu się zmienił. Otwórz jego profil, odśwież klucz i porównaj numer bezpieczeństwa.": "The contact's security key has changed. Open their profile, refresh the key and compare the safety number.",
	"Kod QR wygasł. Pobierz nowy, aby dokończyć parowanie.":                                                         "The QR code expired. Get a new code to finish linking.",
	"Można odłączyć tylko urządzenie dodatkowe.":                                                                    "Only linked devices can be unlinked.",
	"Nagranie audio": "Audio recording",
	"Nie można przygotować pliku do wysłania.":                                         "Could not prepare the file for upload.",
	"Nie udało się odczytać klatki filmu.":                                             "Could not read a video frame.",
	"Nie udało się pobrać adresu QR z Signala. Spróbuj ponownie.":                      "Could not get a QR link from Signal. Try again.",
	"Nie udało się pobrać klucza kontaktu z Signal.":                                   "Could not get the contact's key from Signal.",
	"Nie udało się połączyć z serwerem załączników.":                                   "Could not connect to the attachment server.",
	"Nie udało się zamknąć sesji. Uruchom usługę ponownie.":                            "Could not close the session. Restart the service.",
	"Nie udało się zweryfikować certyfikatu Signala. Sprawdź datę i godzinę telefonu.": "Could not verify Signal's certificate. Check the phone's date and time.",
	"Nieprawidłowa rozmowa.":                                                           "Invalid conversation.",
	"Nieprawidłowa strona.":                                                            "Invalid history page.",
	"Nieprawidłowa wartość ustawienia.":                                                "Invalid setting value.",
	"Nieprawidłowe polecenie.":                                                         "Invalid command.",
	"Nieprawidłowy limit pamięci podręcznej.":                                          "Invalid cache limit.",
	"Nieprawidłowy odbiorca.":                                                          "Invalid recipient.",
	"Nieznane polecenie.":                                                              "Unknown command.",
	"Kontakt jest zablokowany.":                                                        "This contact is blocked.",
	"Brakuje kluczy potrzebnych do szyfrowania rozmowy.":                               "The keys needed to encrypt the call are missing.",
	"Nie udało się zaszyfrować rozmowy.":                                               "Could not encrypt the call.",
	"Nie udało się uruchomić mikrofonu i głośnika.":                                    "Could not start the microphone and speaker.",
	"Połączenie głosowe zostało przerwane.":                                            "The voice call was interrupted.",
	"Rozmowa jest już zakończona.":                                                     "The call has ended.",
	"Przychodzące połączenie głosowe":                                                  "Incoming voice call",
	"Nieodebrane połączenie głosowe":                                                   "Missed voice call",
	"Odbierz":                                                                          "Answer",
	"Odrzuć":                                                                           "Decline",
	"Nieznany rozmówca":                                                                "Unknown caller",
	"Nie udało się połączyć z serwerem rozmów Signala.":                                "Could not connect to the Signal call relay.",
	"Nie udało się pobrać danych serwerów rozmów Signala.":                             "Could not get the Signal call relay configuration.",
	"Nie udało się przygotować połączenia testowego.":                                  "Could not prepare the test call.",
	"Signal odesłał nieobsługiwane parametry połączenia.":                              "Signal returned unsupported call parameters.",
	"Tryb testowy jest ograniczony do skonfigurowanego kontaktu.":                      "This test is limited to the configured contact.",
	"Wybierz rozmowę z innym użytkownikiem Signala.":                                   "Choose a chat with another Signal user.",
	"Nieznane ustawienie.":                                                             "Unknown setting.",
	"Nowa wiadomość":                                                                   "New message",
	"Od wysłania wiadomości minęły 24 godziny.":                                        "The message was sent more than 24 hours ago.",
	"Odłączono to urządzenie od konta Signal.":                                         "This device was unlinked from the Signal account.",
	"Parowanie trwa lub konto jest już połączone.":                                     "Linking is in progress or this device is already linked.",
	"Podgląd tego załącznika jest niedostępny.":                                        "A preview is unavailable for this attachment.",
	"Pobrany plik nie zawiera rozpoznawanego zdjęcia.":                                 "The downloaded file does not contain a recognizable image.",
	"Nie można zapisać zdjęcia w albumie SignalBerry.":                                 "Could not save the picture to the SignalBerry album.",
	"Plik o tej nazwie już istnieje. Wybierz inną nazwę.":                              "A file with that name already exists. Choose another name.",
	"Zapisany załącznik ma nieprawidłowy rozmiar.":                                     "The saved attachment has an incorrect size.",
	"Połącz się z Signalem, aby pobrać film.":                                          "Connect to Signal to download the video.",
	"Połącz się z Signalem, aby pobrać zdjęcie.":                                       "Connect to Signal to download the photo.",
	"Połączenie z serwerem Signal zostało odrzucone.":                                  "The connection to the Signal server was refused.",
	"Połączenie z serwerem załączników zostało przerwane.":                             "The connection to the attachment server was interrupted.",
	"Połączenie zostało przerwane podczas parowania. Pobierz nowy kod QR.":             "The connection was interrupted during linking. Get a new QR code.",
	"Serwer załączników nie zwrócił adresu wysyłania.":                                 "The attachment server did not return an upload address.",
	"Sesja uległa zmianie. Otwórz ponownie rozmowę.":                                   "The session changed. Reopen the conversation.",
	"Signal nie odpowiedział na żądanie kodu QR w wyznaczonym czasie.":                 "The QR code request to Signal timed out.",
	"Signal nie potwierdził odłączenia urządzenia w wyznaczonym czasie.":               "Signal did not confirm unlinking before the request timed out.",
	"Signal nie potwierdził odłączenia urządzenia.":                                    "Signal did not confirm unlinking.",
	"Signal nie potwierdził wysłania.":                                                 "Signal did not confirm that the message was sent.",
	"Signal nie udostępnił identyfikatora autora tej wiadomości.":                      "Signal did not provide an identifier for this message's sender.",
	"Signal nie zwrócił danych do wysłania załącznika.":                                "Signal did not return the information needed to upload the attachment.",
	"Signal odpowiedział, ale nie udało się wczytać sesji z pamięci telefonu.":         "Signal responded, but the local session could not be loaded.",
	"Signal zwrócił nieprawidłowy adres wysyłania.":                                    "Signal returned an invalid upload address.",
	"Ta operacja dotyczy własnych wiadomości.":                                         "This action is available for your own messages.",
	"Ta rozmowa ma włączone znikające wiadomości. Użyj telefonu głównego.":             "This chat uses disappearing messages. Use your primary phone.",
	"Tekst jest za długi (maks. 12 KiB).":                                              "The message is too long (12 KiB maximum).",
	"Telefon główny odłączył to urządzenie.":                                           "Your primary phone unlinked this device.",
	"Ten film jest niedostępny w odtwarzaczu.":                                         "This video is unavailable in the player.",
	"Trwa inna operacja. Spróbuj za chwilę.":                                           "Another operation is in progress. Try again shortly.",
	"Urządzenie odłączono w Signalu. Nie udało się w pełni zamknąć sesji lokalnej.":    "Signal unlinked the device. The local session could not be fully closed.",
	"Urządzenie zostało odłączone.":                                                    "The device was unlinked.",
	"Usługa nie mogła rozpocząć odłączania urządzenia.":                                "The service could not start unlinking the device.",
	"Wiadomość do przekazania jest niedostępna.":                                       "The message to forward is unavailable.",
	"Wiadomość głosowa":                                                                "Voice message",
	"Nagranie nie jest już dostępne.":                                                  "The recording is no longer available.",
	"Ta wiadomość głosowa jest niedostępna.":                                           "This voice message is unavailable.",
	"Nie udało się przygotować wiadomości głosowej.":                                   "Couldn't prepare the voice message.",
	"Nie udało się pobrać wiadomości głosowej.":                                        "Couldn't download the voice message.",
	"Połącz się z Signalem, aby pobrać nagranie.":                                      "Connect to Signal to download the recording.",
	"Wiadomość nie jest już dostępna.":                                                 "The message is no longer available.",
	"Wpisz tekst wiadomości do 12 KiB.":                                                "Enter a message up to 12 KiB.",
	"Wpisz wiadomość lub wybierz plik.":                                                "Enter a message or choose a file.",
	"Wybierz czas przypięcia wiadomości.":                                              "Choose how long to pin the message.",
	"Wybierz emoji reakcji.":                                                           "Choose an emoji reaction.",
	"Wybierz odbiorcę przekazywanej wiadomości.":                                       "Choose a recipient for the forwarded message.",
	"Wybierz plik w pamięci współdzielonej.":                                           "Choose a file in shared storage.",
	"Wybierz zwykły plik z pamięci telefonu.":                                          "Choose a regular file from the phone's storage.",
	"Wykorzystano 10 edycji tej wiadomości.":                                           "This message has reached the limit of 10 edits.",
	"Wysłano do Signal, lecz zapis historii nie powiódł się.":                          "The message was sent to Signal, but could not be saved to history.",
	"Załącznik": "Attachment",
	"Załącznik ma niekompletne dane szyfrowania.":      "The attachment has incomplete encryption data.",
	"Załącznik nie jest już dostępny.":                 "The attachment is no longer available.",
	"Plik załącznika nie jest dostępny w SignalBerry.": "The attachment file is unavailable in SignalBerry.",
	"Zdjęcie":                                        "Photo",
	"Ankieta jest niedostępna.":                      "This poll is unavailable.",
	"Ankieta została zakończona.":                    "This poll has ended.",
	"Ankiety są dostępne w grupach.":                 "Polls are available in groups.",
	"Brak uprawnień do zmiany ustawień grupy.":       "You don't have permission to change these group settings.",
	"Grupa może mieć najwyżej 1000 członków.":        "A group can have up to 1,000 members.",
	"Najpierw wyznacz innego administratora.":        "Make another member an admin first.",
	"Nie należysz do tej grupy.":                     "You aren't a member of this group.",
	"Nie udało się dołączyć do grupy.":               "Could not join the group.",
	"Nie udało się odczytać zaproszenia do grupy.":   "Could not load the group invitation.",
	"Nieprawidłowa grupa Signal.":                    "Invalid Signal group.",
	"Opis grupy może mieć najwyżej 480 znaków.":      "The group description can be up to 480 characters.",
	"Ten build nie obsługuje linków do grup.":        "This build doesn't support group links.",
	"Tylko autor może zakończyć ankietę.":            "Only the poll creator can end it.",
	"W tej grupie pisać mogą tylko administratorzy.": "Only admins can send messages in this group.",
	"Wklej prawidłowy link do grupy Signal.":         "Paste a valid Signal group link.",
	"Wpisz nazwę grupy do 100 znaków.":               "Enter a group name of up to 100 characters.",
	"Wpisz pytanie i od 2 do 20 odpowiedzi.":         "Enter a question and 2 to 20 options.",
	"Wybierz prawidłowy kontakt Signal.":             "Select a valid Signal contact.",
	"Wybierz prawidłową odpowiedź.":                  "Select a valid option.",
	"Wybierz zdjęcie grupy do 8 MiB.":                "Choose a group photo up to 8 MiB.",
	"Zaproszenie do grupy jest niedostępne.":         "The group invitation is unavailable.",
}
