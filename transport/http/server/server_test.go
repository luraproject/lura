// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"html"
	"log"
	"math/big"
	"math/rand"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/logging"
	"golang.org/x/net/http2"
)

func init() {
	rand.Seed(time.Now().Unix())
}

func TestRunServer_TLS(t *testing.T) {
	testKeysAreAvailable(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port := newPort()

	done := make(chan error)
	go func() {
		done <- RunServer(
			ctx,
			config.ServiceConfig{
				Port: port,
				TLS: &config.TLS{
					PublicKey:  "cert.pem",
					PrivateKey: "key.pem",
					CaCerts:    []string{"ca.pem"},
				},
			},
			http.HandlerFunc(dummyHandler),
		)
	}()

	client, err := httpsClient("cert.pem")
	if err != nil {
		t.Error(err)
		return
	}

	<-time.After(100 * time.Millisecond)

	resp, err := client.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	// now lets initialize the global default transport and use a regular
	// client to connect to the server
	InitHTTPDefaultTransport(config.ServiceConfig{
		ClientTLS: &config.ClientTLS{
			CaCerts:             []string{"ca.pem"},
			DisableSystemCaPool: true,
		},
	})
	rawClient := http.Client{}
	resp, err = rawClient.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	cancel()

	if err = <-done; err != nil {
		t.Error(err)
	}
}

func TestRunServer_MTLS(t *testing.T) {
	testKeysAreAvailable(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port := 36517
	done := make(chan error)

	cfg := config.ServiceConfig{
		Port: port,
		TLS: &config.TLS{
			Keys: []config.TLSKeyPair{
				{
					PublicKey:  "cert.pem",
					PrivateKey: "key.pem",
				},
			},
			CaCerts:    []string{"ca.pem"},
			EnableMTLS: true,
		},
		ClientTLS: &config.ClientTLS{
			AllowInsecureConnections: false, // we do not check the server cert
			CaCerts:                  []string{"ca.pem"},
			ClientCerts: []config.ClientTLSCert{
				{
					Certificate: "cert.pem",
					PrivateKey:  "key.pem",
				},
			},
		},
	}
	go func() {
		done <- RunServer(ctx, cfg, http.HandlerFunc(dummyHandler))
	}()

	client, err := mtlsClient("cert.pem", "key.pem")
	if err != nil {
		t.Error(err)
		return
	}

	<-time.After(1000 * time.Millisecond)

	resp, err := client.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	logger := logging.NoOp
	// since test are run in a suite, and `InitHTTPDefaultTransportWithLogger` is
	// used to setup the `http.DefaultTransport` global variable once, we need to
	// create a client here like if it was using the default created with the
	// clientTLS config.
	// This is a copy of the code we can find inside
	// InitHTTPDefaultTransportWithLogger(serviceConfig, nil):
	transport := NewTransport(cfg, logger)

	defClient := http.Client{
		Transport: transport,
	}
	resp, err = defClient.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	cancel()

	if err = <-done; err != nil {
		t.Error(err)
	}
}

func TestRunServer_MTLSOldConfigFormat(t *testing.T) {
	testKeysAreAvailable(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port := 36517
	done := make(chan error)

	cfg := config.ServiceConfig{
		Port: port,
		TLS: &config.TLS{
			PublicKey:  "cert.pem",
			PrivateKey: "key.pem",
			CaCerts:    []string{"ca.pem"},
			EnableMTLS: true,
		},
		ClientTLS: &config.ClientTLS{
			AllowInsecureConnections: false, // we do not check the server cert
			CaCerts:                  []string{"ca.pem"},
			ClientCerts: []config.ClientTLSCert{
				{
					Certificate: "cert.pem",
					PrivateKey:  "key.pem",
				},
			},
		},
	}
	go func() {
		done <- RunServer(ctx, cfg, http.HandlerFunc(dummyHandler))
	}()

	client, err := mtlsClient("cert.pem", "key.pem")
	if err != nil {
		t.Error(err)
		return
	}

	<-time.After(1000 * time.Millisecond)

	resp, err := client.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	logger := logging.NoOp
	// since test are run in a suite, and `InitHTTPDefaultTransportWithLogger` is
	// used to setup the `http.DefaultTransport` global variable once, we need to
	// create a client here like if it was using the default created with the
	// clientTLS config.
	// This is a copy of the code we can find inside
	// InitHTTPDefaultTransportWithLogger(serviceConfig, nil):
	transport := NewTransport(cfg, logger)

	defClient := http.Client{
		Transport: transport,
	}
	resp, err = defClient.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	cancel()

	if err = <-done; err != nil {
		t.Error(err)
	}
}

func TestRunServer_plain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port := newPort()

	done := make(chan error)
	go func() {
		done <- RunServer(
			ctx,
			config.ServiceConfig{Port: port},
			http.HandlerFunc(dummyHandler),
		)
	}()

	<-time.After(100 * time.Millisecond)

	resp, err := http.Get(fmt.Sprintf("http://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}
	cancel()

	if err = <-done; err != nil {
		t.Error(err)
	}
}

func TestRunServer_h2c(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port := newPort()

	done := make(chan error)
	go func() {
		done <- RunServer(
			ctx,
			config.ServiceConfig{
				Port:   port,
				UseH2C: true,
			},
			http.HandlerFunc(dummyHandler),
		)
	}()

	<-time.After(100 * time.Millisecond)

	client := h2cClient()
	resp, err := client.Get(fmt.Sprintf("http://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}
	cancel()

	if err = <-done; err != nil {
		t.Error(err)
	}
}

func TestRunServer_disabledTLS(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error)

	port := newPort()

	go func() {
		done <- RunServer(
			ctx,
			config.ServiceConfig{
				Port: port,
				TLS: &config.TLS{
					IsDisabled: true,
				}},
			http.HandlerFunc(dummyHandler),
		)
	}()

	<-time.After(100 * time.Millisecond)

	resp, err := http.Get(fmt.Sprintf("http://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}
	cancel()

	if err = <-done; err != nil {
		t.Error(err)
	}
}

func TestRunServer_err(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error)
	for _, tc := range []struct {
		cfg *config.TLS
		err error
	}{
		{
			cfg: &config.TLS{},
			err: ErrPublicKey,
		},
		{
			cfg: &config.TLS{
				PublicKey: "unknown",
			},
			err: ErrPrivateKey,
		},
	} {
		go func() {
			done <- RunServer(
				ctx,
				config.ServiceConfig{TLS: tc.cfg},
				http.HandlerFunc(dummyHandler),
			)
		}()
		if err := <-done; err != tc.err {
			t.Error(err)
		}
	}
}

func TestRunServer_errBadKeys(t *testing.T) {
	done := make(chan error)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- RunServer(
			ctx,
			config.ServiceConfig{TLS: &config.TLS{
				PublicKey:  "unknown",
				PrivateKey: "unknown",
			}},
			http.HandlerFunc(dummyHandler),
		)
	}()
	if err := <-done; err == nil || err.Error() != "open unknown: no such file or directory" {
		t.Error(err)
	}
}

func Test_parseTLSVersion(t *testing.T) {
	for _, tc := range []struct {
		in  string
		out uint16
	}{
		{in: "SSL3.0", out: tls.VersionSSL30},
		{in: "TLS10", out: tls.VersionTLS10},
		{in: "TLS11", out: tls.VersionTLS11},
		{in: "TLS12", out: tls.VersionTLS12},
		{in: "TLS13", out: tls.VersionTLS13},
		{in: "Unknown", out: tls.VersionTLS13},
	} {
		if res := parseTLSVersion(tc.in); res != tc.out {
			t.Errorf("input %s generated output %d. expected: %d", tc.in, res, tc.out)
		}
	}
}

func Test_parseCurveIDs(t *testing.T) {
	original := []uint16{1, 2, 3}
	cs := parseCurveIDs(original)
	for k, v := range cs {
		if original[k] != uint16(v) {
			t.Errorf("unexpected curves %v. expected: %v", cs, original)
		}
	}
}

func TestTLSKeyExchange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		curves []uint16
		want   tls.CurveID
	}{
		{name: "default curves", want: tls.X25519MLKEM768},
		{name: "explicit classical curves", curves: []uint16{uint16(tls.CurveP256)}, want: tls.CurveP256},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cert, err := tls.LoadX509KeyPair("cert.pem", "key.pem")
			if err != nil {
				t.Fatal(err)
			}
			serverConf := ParseTLSConfig(&config.TLS{CurvePreferences: tc.curves})
			serverConf.Certificates = []tls.Certificate{cert}

			ln, err := tls.Listen("tcp", "127.0.0.1:0", serverConf)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				// the handshake error, if any, is reported by the client side
				_ = conn.(*tls.Conn).Handshake()
			}()

			clientConf := ParseClientTLSConfigWithLogger(&config.ClientTLS{
				CaCerts:             []string{"cert.pem"},
				DisableSystemCaPool: true,
				CurvePreferences:    tc.curves,
			}, logging.NoOp)
			conn, err := tls.Dial("tcp", ln.Addr().String(), clientConf)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			if have := conn.ConnectionState().CurveID; have != tc.want {
				t.Errorf("unexpected key exchange. have: %s, want: %s", have, tc.want)
			}
		})
	}
}

func Test_parseCipherSuites(t *testing.T) {
	original := []uint16{1, 2, 3}
	cs := parseCipherSuites(original)
	for k, v := range cs {
		if original[k] != uint16(v) {
			t.Errorf("unexpected ciphersuites %v. expected: %v", cs, original)
		}
	}
}

func dummyHandler(rw http.ResponseWriter, req *http.Request) {
	fmt.Fprintf(rw, "Hello, %q", html.EscapeString(req.URL.Path))
}

func testKeysAreAvailable(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		log.Fatal(err)
	}

	for _, k := range []string{"cert.pem", "key.pem"} {
		var exists bool
		for _, file := range files {
			if file.Name() == k {
				exists = true
				break
			}
		}
		if !exists {
			t.Errorf("file %s not present", k)
		}
	}
}

func httpsClient(cert string) (*http.Client, error) {
	cer, err := os.ReadFile(cert)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	ok := roots.AppendCertsFromPEM(cer)
	if !ok {
		return nil, errors.New("failed to parse root certificate")
	}
	tlsConf := &tls.Config{
		MinVersion:               tls.VersionTLS12,
		CurvePreferences:         []tls.CurveID{tls.CurveP521, tls.CurveP384, tls.CurveP256},
		PreferServerCipherSuites: true,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
		},
		RootCAs: roots,
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConf}}, nil
}

func mtlsClient(certPath, keyPath string) (*http.Client, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, err
	}

	cacer, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	ok := roots.AppendCertsFromPEM(cacer)
	if !ok {
		return nil, errors.New("failed to parse root certificate")
	}
	tlsConf := &tls.Config{
		MinVersion:               tls.VersionTLS12,
		CurvePreferences:         []tls.CurveID{tls.CurveP521, tls.CurveP384, tls.CurveP256},
		PreferServerCipherSuites: true,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
		},
		RootCAs:      roots,
		Certificates: []tls.Certificate{cert},
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConf}}, nil
}

// h2cClient initializes client which executes cleartext http2 requests
func h2cClient() *http.Client {
	return &http.Client{
		Transport: &http2.Transport{
			DialTLSContext: func(_ context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
				return net.Dial(network, addr)
			},
			AllowHTTP: true,
		},
	}
}

// newPort returns random port numbers to avoid port collisions during the tests
func newPort() int {
	return 16666 + rand.Intn(40000) // skipcq: GSC-G404
}

func TestRunServer_MultipleTLS(t *testing.T) {
	testKeysAreAvailable(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port := newPort()

	done := make(chan error)
	go func() {
		done <- RunServer(
			ctx,
			config.ServiceConfig{
				Port: port,
				TLS: &config.TLS{
					CaCerts: []string{"ca.pem", "exampleca.pem"},
					Keys: []config.TLSKeyPair{
						{
							PublicKey:  "cert.pem",
							PrivateKey: "key.pem",
						},
						{
							PublicKey:  "examplecert.pem",
							PrivateKey: "examplekey.pem",
						},
					},
				},
			},
			http.HandlerFunc(dummyHandler),
		)
	}()

	client, err := httpsClient("cert.pem")
	if err != nil {
		t.Error(err)
		return
	}

	<-time.After(100 * time.Millisecond)

	resp, err := client.Get(fmt.Sprintf("https://localhost:%d", port))
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	client, err = httpsClient("examplecert.pem")
	if err != nil {
		t.Error(err)
		return
	}
	_, err = client.Get(fmt.Sprintf("https://127.0.0.1:%d", port))
	// should fail, because it will be served with cert.pem
	if err == nil || strings.Contains(err.Error(), "bad certificate") {
		t.Error("expected to have 'bad certificate' error")
		return
	}

	req, _ := http.NewRequest("GET", fmt.Sprintf("https://example.com:%d", port), http.NoBody)
	overrideHostTransport(client)
	resp, err = client.Do(req)
	if err != nil {
		t.Error(err)
		return
	}
	if resp.StatusCode != 200 {
		t.Errorf("unexpected status code: %d", resp.StatusCode)
		return
	}

	cancel()
	if err = <-done; err != nil {
		t.Error(err)
	}
}

// overrideHostTransport subtitutes the actual address that the request will
// connecto (overriding the dns resolution).
func overrideHostTransport(client *http.Client) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	if client.Transport != nil {
		if tt, ok := client.Transport.(*http.Transport); ok {
			t = tt
		}
	}
	myDialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		DualStack: true,
	}
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		overrideAddress := net.JoinHostPort("127.0.0.1", port)
		return myDialer.DialContext(ctx, network, overrideAddress)
	}
	client.Transport = t
}

func TestParseTLSConfig_disableKeysAsClientCA(t *testing.T) {
	dir := t.TempDir()
	clientEKU := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}

	// the CA listed in ca_certs to issue client certificates
	clientCA := newTestCert(t, "client-ca", true, nil, nil)
	// the chain that issued the server certificate, deployed as a fullchain in tls.keys
	serverRoot := newTestCert(t, "server-root", true, nil, nil)
	serverInt := newTestCert(t, "server-intermediate", true, nil, serverRoot)
	serverLeaf := newTestCert(t, "localhost", false, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, serverInt)

	fromClientCA := newTestCert(t, "client-from-ca-certs", false, clientEKU, clientCA)
	fromServerInt := newTestCert(t, "client-from-server-intermediate", false, clientEKU, serverInt)

	caCerts := writeTestFile(t, dir, "client-ca.pem", clientCA.pem)
	fullchain := writeTestFile(t, dir, "fullchain.pem", append(serverLeaf.pem, serverInt.pem...))

	for _, tc := range []struct {
		name                  string
		disableKeysAsClientCA bool
		disableSystemCaPool   bool
		client                *testCert
		accepted              bool
	}{
		{"default: client from ca_certs", false, true, fromClientCA, true},
		{"default: client from the tls.keys chain", false, true, fromServerInt, true},
		{"disabled: client from ca_certs", true, true, fromClientCA, true},
		{"disabled: client from the tls.keys chain", true, true, fromServerInt, false},
		{"disabled, system pool: client from ca_certs", true, false, fromClientCA, true},
		{"disabled, system pool: client from the tls.keys chain", true, false, fromServerInt, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := new(bytes.Buffer)
			logger, err := logging.NewLogger("WARNING", buf, "")
			if err != nil {
				t.Fatal(err)
			}
			tlsConfig := ParseTLSConfigWithLogger(&config.TLS{
				EnableMTLS:            true,
				DisableSystemCaPool:   tc.disableSystemCaPool,
				DisableKeysAsClientCA: tc.disableKeysAsClientCA,
				CaCerts:               []string{caCerts},
				Keys:                  []config.TLSKeyPair{{PublicKey: fullchain, PrivateKey: "unused"}},
			}, logger)
			if tlsConfig == nil || tlsConfig.ClientCAs == nil {
				t.Fatal("mTLS enabled without a client CA pool")
			}
			if tlsConfig.ClientAuth != tls.RequireAndVerifyClientCert {
				t.Errorf("unexpected client auth: have %v, want %v", tlsConfig.ClientAuth, tls.RequireAndVerifyClientCert)
			}
			// skipcq: GO-S1031 the test only checks which CAs are in the pool; the generated certificates have no revocation data
			_, err = tc.client.cert.Verify(x509.VerifyOptions{Roots: tlsConfig.ClientCAs, KeyUsages: clientEKU})
			if accepted := err == nil; accepted != tc.accepted {
				t.Errorf("client certificate accepted: have %v, want %v (verify error: %v)", accepted, tc.accepted, err)
			}
			warned := strings.Contains(buf.String(), "tls.disable_keys_as_client_ca")
			if want := !tc.disableKeysAsClientCA; warned != want {
				t.Errorf("warning logged: have %v, want %v (log: %q)", warned, want, buf.String())
			}
		})
	}
}

func TestParseTLSConfig_noKeysNoWarning(t *testing.T) {
	buf := new(bytes.Buffer)
	logger, err := logging.NewLogger("WARNING", buf, "")
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig := ParseTLSConfigWithLogger(&config.TLS{EnableMTLS: true, DisableSystemCaPool: true}, logger)
	if tlsConfig == nil || tlsConfig.ClientCAs == nil {
		t.Fatal("mTLS enabled without a client CA pool")
	}
	if strings.Contains(buf.String(), "tls.disable_keys_as_client_ca") {
		t.Errorf("unexpected warning without tls.keys: %q", buf.String())
	}
}

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCert(t *testing.T, cn string, isCA bool, eku []x509.ExtKeyUsage, parent *testCert) *testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := crand.Int(crand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  isCA,
		BasicConstraintsValid: true,
		ExtKeyUsage:           eku,
		KeyUsage:              x509.KeyUsageDigitalSignature,
	}
	if isCA {
		tpl.KeyUsage |= x509.KeyUsageCertSign
	}
	signer, signerKey := tpl, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(crand.Reader, tpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCert{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func writeTestFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
