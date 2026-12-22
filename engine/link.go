package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"syscall"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
)

func (a *account) link(history bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.State != "unlinked" {
		return errors.New("Parowanie trwa lub konto jest już połączone.")
	}
	a.state = status{State: "linking"}
	diagnose(a.ctx, "signal link requested")
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		var qrReceived bool
		var failure error
		for r := range signalmeow.PerformProvisioning(a.ctx, a.devices, "SignalBerry", history) {
			if r.Err != nil {
				failure = r.Err
				break
			}
			switch r.State {
			case signalmeow.StateProvisioningURLReceived:
				if r.ProvisioningURL == "" {
					continue
				}
				qrReceived = true
				diagnose(a.ctx, "signal linking address received")
				a.mu.Lock()
				a.state = status{State: "qr", QR: r.ProvisioningURL}
				a.mu.Unlock()
			case signalmeow.StateProvisioningDataReceived:
				if r.ProvisioningData == nil {
					continue
				}
				d, err := a.devices.DeviceByACI(a.ctx, r.ProvisioningData.ACI)
				if err == nil && d != nil && d.IsDeviceLoggedIn() {
					diagnose(a.ctx, "signal link completed")
					a.start(d)
					return
				}
				diagnose(a.ctx, "signal linked session load failed error=%s", diagnosticError(err))
				a.linkFailed("Signal odpowiedział, ale nie udało się wczytać sesji z pamięci telefonu.")
				return
			}
		}
		diagnose(a.ctx, "signal link ended error=%s", diagnosticError(failure))
		a.linkFailed(provisioningNotice(failure, qrReceived))
	}()
	return nil
}

func (a *account) linkFailed(message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state = status{State: "unlinked", Notice: message}
}

func provisioningNotice(err error, qrReceived bool) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var network net.Error
	// Report the phase and error class without exposing the provisioning URI,
	// phone number, or data from the service's response.
	switch {
	case errors.As(err, &dns):
		return "DNS telefonu nie może odnaleźć serwera Signal (chat.signal.org)."
	case errors.As(err, &cert):
		return "Nie udało się zweryfikować certyfikatu Signala. Sprawdź datę i godzinę telefonu."
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return "BlackBerry odmówił dostępu usługi SignalBerry do sieci."
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "BlackBerry nie ma trasy sieciowej do serwera Signal."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "Połączenie z serwerem Signal zostało odrzucone."
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		if qrReceived {
			return "Kod QR wygasł. Pobierz nowy, aby dokończyć parowanie."
		}
		return "Signal nie odpowiedział na żądanie kodu QR w wyznaczonym czasie."
	case qrReceived:
		return "Połączenie zostało przerwane podczas parowania. Pobierz nowy kod QR."
	default:
		return "Nie udało się pobrać adresu QR z Signala. Spróbuj ponownie."
	}
}
