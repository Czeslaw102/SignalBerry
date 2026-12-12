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
}

var englishText = map[string]string{
	"Anulowano wysyłanie filmu.": "Video sending cancelled.",
	"Nie udało się przygotować mniejszego filmu. Możesz wysłać go bez kompresji.": "Could not prepare a smaller video. You can send it without compression.",
	"Awatar ma nieobsługiwany rozmiar.":                                           "The avatar size is unsupported.",
	"BlackBerry nie ma trasy sieciowej do serwera Signal.":                        "BlackBerry cannot reach the Signal server.",
	"BlackBerry odmówił dostępu usługi SignalBerry do sieci.":                     "BlackBerry denied the SignalBerry service access to the network.",
	"Brak połączenia z Signalem.":                                                 "No connection to Signal.",
	"Cytowana wiadomość jest niedostępna.":                                        "The quoted message is unavailable.",
	"DNS telefonu nie może odnaleźć serwera Signal (chat.signal.org).":            "The phone's DNS cannot find the Signal server (chat.signal.org).",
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
	"Nieznane ustawienie.":                                                             "Unknown setting.",
	"Nowa wiadomość":                                                                   "New message",
	"Od wysłania wiadomości minęły 24 godziny.":                                        "The message was sent more than 24 hours ago.",
	"Odłączono to urządzenie od konta Signal.":                                         "This device was unlinked from the Signal account.",
	"Parowanie trwa lub konto jest już połączone.":                                     "Linking is in progress or this device is already linked.",
	"Plik przekracza limit 90 MiB.":                                                    "The file exceeds the 90 MiB limit.",
	"Film nadal przekracza limit wysyłki 90 MiB.":                                      "The video still exceeds the 90 MiB upload limit.",
	"Podgląd tego załącznika jest niedostępny.":                                        "A preview is unavailable for this attachment.",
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
	"Załącznik jest niedostępny lub przekracza limit 90 MiB.": "The attachment is unavailable or exceeds the 90 MiB limit.",
	"Załącznik ma niekompletne dane szyfrowania.":             "The attachment has incomplete encryption data.",
	"Załącznik nie jest już dostępny.":                        "The attachment is no longer available.",
	"Zdjęcie":                                                 "Photo",
}
