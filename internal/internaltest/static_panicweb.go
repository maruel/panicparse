// Copyright 2020 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Recorded panicweb goroutine output for stack parsing tests.

package internaltest

// staticPanicweb is a snapshot created by running:
//
//	bash static_panicweb.sh
//
// Not using go:generate here since it takes 2 minutes to complete.
const staticPanicweb = `goroutine 162 [running]:
runtime/pprof.writeGoroutineStacks({0xdf9cf0, 0x2ea55314e0f0})
	/goroot/src/runtime/pprof/pprof.go:816 +0x69
runtime/pprof.writeGoroutine({0xdf9cf0?, 0x2ea55314e0f0?}, 0x2ea55312eb00?)
	/goroot/src/runtime/pprof/pprof.go:779 +0x25
runtime/pprof.(*Profile).WriteTo(0xe52b20?, {0xdf9cf0?, 0x2ea55314e0f0?}, 0xc?)
	/goroot/src/runtime/pprof/pprof.go:405 +0x149
net/http/pprof.handler.ServeHTTP({0x2ea552ee2341, 0x9}, {0xdfcf58, 0x2ea55314e0f0}, 0x2ea553132500)
	/goroot/src/net/http/pprof/pprof.go:272 +0x554
net/http/pprof.Index({0xdfcf58, 0x2ea55314e0f0}, 0x2ea553132500?)
	/goroot/src/net/http/pprof/pprof.go:391 +0xdc
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea55314e0f0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea55314e0f0}, 0x2ea553132500)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea55302c2c0?}, {0xdfcf58?, 0x2ea55314e0f0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea5530381b0, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 1 [chan receive, 2 minutes]:
main.main()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main.go:153 +0x9a5

goroutine 9 [IO wait]:
internal/poll.runtime_pollWait(0x77bdf0683c00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea552fc7000?, 0x100?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Accept(0x2ea552fc7000)
	/goroot/src/internal/poll/fd_unix.go:618 +0x27d
net.(*netFD).accept(0x2ea552fc7000)
	/goroot/src/net/fd_unix.go:149 +0x29
net.(*TCPListener).accept(0x2ea552f7cbc0)
	/goroot/src/net/tcpsock_posix.go:159 +0x1b
net.(*TCPListener).Accept(0x2ea552f7cbc0)
	/goroot/src/net/tcpsock.go:387 +0x30
net/http.(*Server).Serve(0x2ea552fed180, {0xdfce08, 0x2ea552f7cbc0})
	/goroot/src/net/http/server.go:3578 +0x379
created by main.main in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main.go:117 +0x42e

goroutine 13 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0683800, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553112000?, 0x2ea552f7cca1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553112000, {0x2ea552f7cca1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553112000, {0x2ea552f7cca1?, 0x79c320?, 0x2ea552fed180?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea55310a008, {0x2ea552f7cca1?, 0x2ea553100000?, 0x2ea552f5d758?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea552f7cc80)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 18
	/goroot/src/net/http/server.go:738 +0xba

goroutine 11 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea552fed400)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 10
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 12 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea552fed400)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 10
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 18 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea553096870}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea553096870?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea553096870}, 0x2ea552fed540)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea552f7cc80?}, {0xdfcf58?, 0x2ea553096870?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea55310e090, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 34 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0683a00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea552fc7100?, 0x2ea5530dc000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea552fc7100, {0x2ea5530dc000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea552fc7100, {0x2ea5530dc000?, 0x2ea55319c3b0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea552eba238, {0x2ea5530dc000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea552fed400, {0x2ea5530dc000?, 0x0?, 0x0?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea552f909c0, {0x2ea552fc5000, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea55318a000, {0x2ea552fc5000?, 0xe8ce80?, 0x2ea55319c500?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55318c000, {0x2ea552fc5000?, 0x10000000000?, 0x77bdf0807260?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319c5f8?, {0x2ea552fc5000?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea553192000, {0x2ea552fc5000, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea553192000})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 38 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0683200, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea552fc7200?, 0x2ea5530e7000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea552fc7200, {0x2ea5530e7000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea552fc7200, {0x2ea5530e7000?, 0x2ea55319dbb0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea552eba258, {0x2ea5530e7000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea552fed7c0, {0x2ea5530e7000?, 0x0?, 0x2ea55319dcc0?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea552f90a80, {0x2ea553040800, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea55318a090, {0x2ea553040800?, 0x2ea55319dcf8?, 0x2ea55319dd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55318c140, {0x2ea553040800?, 0x10000000000?, 0x77bdf066aea8?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319ddf8?, {0x2ea553040800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea553192080, {0x2ea553040800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea553192080})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 14 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea553212000}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea553212000?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea553212000}, 0x2ea553032000)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea55302c000?}, {0xdfcf58?, 0x2ea553212000?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea552fc83f0, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 36 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5531a0140)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 35
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 37 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5531a0140)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 35
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 50 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0683400, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea552fc7180?, 0x2ea55302c021?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea552fc7180, {0x2ea55302c021, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea552fc7180, {0x2ea55302c021?, 0x0?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea552eba248, {0x2ea55302c021?, 0x0?, 0x0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea55302c000)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 14
	/goroot/src/net/http/server.go:738 +0xba

goroutine 15 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0683600, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5531ac000?, 0x2ea5531b0000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5531ac000, {0x2ea5531b0000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5531ac000, {0x2ea5531b0000?, 0x2ea55319cbb0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea5531a2018, {0x2ea5531b0000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5531a0140, {0x2ea5531b0000?, 0x0?, 0x2ea55319ccc0?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea5531ae000, {0x2ea553214800, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea552eca390, {0x2ea553214800?, 0x2ea55319ccf8?, 0x2ea55319cd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea552fd0d70, {0x2ea553214800?, 0x10000000064?, 0x77bda82dd788?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319cdf8?, {0x2ea553214800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea552f7cdc0, {0x2ea553214800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea552f7cdc0})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 68 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5532b4000}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532b4000?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532b4000}, 0x2ea5532a8000)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532a2000?}, {0xdfcf58?, 0x2ea5532b4000?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea552fc8630, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 66 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea552fed7c0)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 16
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 67 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea552fed7c0)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 16
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 19 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea55303e000}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea55303e000?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea55303e000}, 0x2ea553032140)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea55302c0c0?}, {0xdfcf58?, 0x2ea55303e000?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea55310e1b0, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 82 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0683000, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553112080?, 0x2ea55302c0e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553112080, {0x2ea55302c0e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553112080, {0x2ea55302c0e1?, 0x2ea5531a4070?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea55310a018, {0x2ea55302c0e1?, 0x0?, 0x2ea55318c0a0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea55302c0c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 19
	/goroot/src/net/http/server.go:738 +0xba

goroutine 42 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5532b40f0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532b40f0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532b40f0}, 0x2ea5532a8140)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532a2100?}, {0xdfcf58?, 0x2ea5532b40f0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea553180360, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 40 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5531a03c0)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 39
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 41 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5531a03c0)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 39
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 98 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068f800, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea552fc7280?, 0x2ea5532a2021?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea552fc7280, {0x2ea5532a2021, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea552fc7280, {0x2ea5532a2021?, 0x2ea552f92690?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea552eba260, {0x2ea5532a2021?, 0x0?, 0x2ea552fd0e10?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532a2000)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 68
	/goroot/src/net/http/server.go:738 +0xba

goroutine 51 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf0682e00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5531ac080?, 0x2ea5531b4000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5531ac080, {0x2ea5531b4000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5531ac080, {0x2ea5531b4000?, 0x2ea55319ebb0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea5531a2028, {0x2ea5531b4000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5531a03c0, {0x2ea5531b4000?, 0x2e0000000000?, 0x2ea55319ecc0?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea5531ae060, {0x2ea5532b6800, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea553226018, {0x2ea5532b6800?, 0x2ea55319ecf8?, 0x2ea55319ed00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55320a0a0, {0x2ea5532b6800?, 0x10000000010?, 0x77bda82df8a8?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319edf8?, {0x2ea5532b6800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea553216040, {0x2ea5532b6800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea553216040})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 55 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5532120f0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532120f0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532120f0}, 0x2ea553240280)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532160c0?}, {0xdfcf58?, 0x2ea5532120f0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea553202240, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 53 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea553240140)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 52
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 54 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea553240140)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 52
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 99 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068f400, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5531ac100?, 0x2ea5532a2121?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5531ac100, {0x2ea5532a2121, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5531ac100, {0x2ea5532a2121?, 0x0?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea5531a2030, {0x2ea5532a2121?, 0x0?, 0x0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532a2100)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 42
	/goroot/src/net/http/server.go:738 +0xba

goroutine 20 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068f600, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553244000?, 0x2ea55321d000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553244000, {0x2ea55321d000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553244000, {0x2ea55321d000?, 0x2ea553100070?, 0x73?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553242008, {0x2ea55321d000?, 0x42d0da?, 0x1?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea553240140, {0x2ea55321d000?, 0x2ea55319cca0?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea553246000, {0x2ea5532b7800, 0x800, 0x8e90f3?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea553128018, {0x2ea5532b7800?, 0x48ee85?, 0x2ea55319cd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea553130000, {0x2ea5532b7800?, 0x10000000010?, 0x77bda82df8a8?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319cdf8?, {0x2ea5532b7800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea553106040, {0x2ea5532b7800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea553106040})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 24 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1400, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553244280?, 0x2ea5531060e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553244280, {0x2ea5531060e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553244280, {0x2ea5531060e1?, 0x0?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553242040, {0x2ea5531060e1?, 0x0?, 0x0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5531060c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 65
	/goroot/src/net/http/server.go:738 +0xba

goroutine 43 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5532b41e0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532b41e0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532b41e0}, 0x2ea5532a8280)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532a2200?}, {0xdfcf58?, 0x2ea5532b41e0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea5531803f0, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 22 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea553132140)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 21
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 23 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea553132140)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 21
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 100 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068f000, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5531ac180?, 0x2ea5532a2221?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5531ac180, {0x2ea5532a2221, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5531ac180, {0x2ea5532a2221?, 0x0?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea5531a2038, {0x2ea5532a2221?, 0x0?, 0x0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532a2200)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 43
	/goroot/src/net/http/server.go:738 +0xba

goroutine 101 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068f200, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553112100?, 0x2ea553140000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553112100, {0x2ea553140000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553112100, {0x2ea553140000?, 0x2ea55319cbb0?, 0x4d?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea55310a028, {0x2ea553140000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea553132140, {0x2ea553140000?, 0x2e0000000000?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea55313e000, {0x2ea5531c4000, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea5532bc018, {0x2ea5531c4000?, 0xe8ce80?, 0x2ea55319cd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55329e230, {0x2ea5531c4000?, 0x1010000000010?, 0x77bda831e2c8?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319cdf8?, {0x2ea5531c4000?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea5532a2300, {0x2ea5531c4000, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea5532a2300})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 105 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068ee00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5532da000?, 0x2ea5532d5000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5532da000, {0x2ea5532d5000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5532da000, {0x2ea5532d5000?, 0x2ea5532a0210?, 0x73?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553282010, {0x2ea5532d5000?, 0x1?, 0x1?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5532a8500, {0x2ea5532d5000?, 0x2ea5531424a0?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea5532a4120, {0x2ea553215800, 0x800, 0x8e90f3?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea5532bc0a8, {0x2ea553215800?, 0x48ee85?, 0x0?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55329e370, {0x2ea553215800?, 0x10000000010?, 0x77bda82dd788?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea5531425f8?, {0x2ea553215800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea5532a2380, {0x2ea553215800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea5532a2380})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 103 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5532a8500)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 102
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 104 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5532a8500)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 102
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 56 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068ec00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553244080?, 0x2ea5532160e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553244080, {0x2ea5532160e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553244080, {0x2ea5532160e1?, 0x2ea553206050?, 0xe?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553242010, {0x2ea5532160e1?, 0x7928e0?, 0x2ea553240140?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532160c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 55
	/goroot/src/net/http/server.go:738 +0xba

goroutine 109 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bdf068ea00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5532da080?, 0x2ea5532dd000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5532da080, {0x2ea5532dd000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5532da080, {0x2ea5532dd000?, 0x2ea5532a0330?, 0x73?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553282020, {0x2ea5532dd000?, 0x0?, 0x1?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5532a8780, {0x2ea5532dd000?, 0x2ea5531434a0?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea5532a4180, {0x2ea553258800, 0x800, 0x8e90f3?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea5532bc138, {0x2ea553258800?, 0x48ee85?, 0x0?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55329e4b0, {0x2ea553258800?, 0x10000000010?, 0x77bda8320668?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea5531435f8?, {0x2ea553258800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea5532a2400, {0x2ea553258800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea5532a2400})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 107 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5532a8780)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 106
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 108 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5532a8780)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 106
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 57 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5532121e0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532121e0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532121e0}, 0x2ea5532403c0)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532161c0?}, {0xdfcf58?, 0x2ea5532121e0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea553202360, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 58 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e2000, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553244100?, 0x2ea5532161e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553244100, {0x2ea5532161e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553244100, {0x2ea5532161e1?, 0x2ea55322e180?, 0x180?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553242018, {0x2ea5532161e1?, 0x2ea5532a2380?, 0x2ea55329e2d0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532161c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 57
	/goroot/src/net/http/server.go:738 +0xba

goroutine 113 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5532122d0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532122d0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532122d0}, 0x2ea5532a8b40)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532a2480?}, {0xdfcf58?, 0x2ea5532122d0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea5532ac6c0, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 111 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5532a8a00)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 110
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 112 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5532a8a00)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 110
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 59 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL1Handler({0xdfcf58, 0x2ea5531c8000}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:45 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5531c8000?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5531c8000}, 0x2ea553240500)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532162c0?}, {0xdfcf58?, 0x2ea5531c8000?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea553202480, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 44 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1c00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553244180?, 0x2ea5532162e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553244180, {0x2ea5532162e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553244180, {0x2ea5532162e1?, 0x2ea55329a150?, 0xe?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553242020, {0x2ea5532162e1?, 0x7928e0?, 0x2ea5532a8a00?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532162c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 59
	/goroot/src/net/http/server.go:738 +0xba

goroutine 60 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1e00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5532da100?, 0x2ea5532e1000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5532da100, {0x2ea5532e1000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5532da100, {0x2ea5532e1000?, 0x2ea5532a0330?, 0x73?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553282038, {0x2ea5532e1000?, 0x0?, 0x1?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5532a8a00, {0x2ea5532e1000?, 0x2ea5531434a0?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea5532a41e0, {0x2ea5532d2800, 0x800, 0x8e90f3?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea5532260a8, {0x2ea5532d2800?, 0x48ee85?, 0x0?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55320a370, {0x2ea5532d2800?, 0x10000000010?, 0x77bda82df088?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea5531435f8?, {0x2ea5532d2800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea553216380, {0x2ea5532d2800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea553216380})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 64 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1800, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5532da180?, 0x2ea5532a24a1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5532da180, {0x2ea5532a24a1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5532da180, {0x2ea5532a24a1?, 0x2ea553206120?, 0xe?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553282040, {0x2ea5532a24a1?, 0x7928e0?, 0x2ea553240780?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532a2480)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 113
	/goroot/src/net/http/server.go:738 +0xba

goroutine 62 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea553240780)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 61
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 63 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea553240780)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 61
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 114 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1a00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553244200?, 0x2ea553267000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553244200, {0x2ea553267000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553244200, {0x2ea553267000?, 0x2ea5532a0330?, 0x73?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553242038, {0x2ea553267000?, 0x0?, 0x1?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea553240780, {0x2ea553267000?, 0x2ea5531434a0?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea553246180, {0x2ea5531c5000, 0x800, 0x8e90f3?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea5532bc1c8, {0x2ea5531c5000?, 0x48ee85?, 0x0?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea55329e640, {0x2ea5531c5000?, 0x10000000010?, 0x77bda831e2c8?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea5531435f8?, {0x2ea5531c5000?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea5532a2540, {0x2ea5531c5000, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea5532a2540})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 118 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL2Handler({0xdfcf58, 0x2ea5532b42d0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:56 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5532b42d0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5532b42d0}, 0x2ea5532a8f00)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5532a25c0?}, {0xdfcf58?, 0x2ea5532b42d0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea5532ac900, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 116 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5532a8dc0)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 115
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 117 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5532a8dc0)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 115
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 65 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL2Handler({0xdfcf58, 0x2ea55314e000}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:56 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea55314e000?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea55314e000}, 0x2ea553132280)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5531060c0?}, {0xdfcf58?, 0x2ea55314e000?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea553202750, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 83 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1600, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5532da200?, 0x2ea5532e7000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5532da200, {0x2ea5532e7000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5532da200, {0x2ea5532e7000?, 0x2ea55319dbb0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553282050, {0x2ea5532e7000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5532a8dc0, {0x2ea5532e7000?, 0x0?, 0x2ea55319dcc0?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea5532a42a0, {0x2ea5532d3000, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea55304e018, {0x2ea5532d3000?, 0x2ea55319dcf8?, 0x2ea55319dd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea553028140, {0x2ea5532d3000?, 0x10000000000?, 0x77bda82df088?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea55319ddf8?, {0x2ea5532d3000?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea55302c1c0, {0x2ea5532d3000, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea55302c1c0})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 87 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda82e1200, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553066000?, 0x2ea553045000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553066000, {0x2ea553045000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553066000, {0x2ea553045000?, 0x2ea552f5dbb0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553002018, {0x2ea553045000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea5530323c0, {0x2ea553045000?, 0x2e0000000000?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea55302e0c0, {0x2ea553150800, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea55304e0a8, {0x2ea553150800?, 0xe8ce80?, 0x2ea552f5dd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea553028280, {0x2ea553150800?, 0x10000000010?, 0x77bdf0689be0?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea552f5ddf8?, {0x2ea553150800?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea55302c240, {0x2ea553150800, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea55302c240})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 85 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea5530323c0)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 84
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 86 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea5530323c0)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 84
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 119 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda829fa00, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea5532da280?, 0x2ea5532a25e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea5532da280, {0x2ea5532a25e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea5532da280, {0x2ea5532a25e1?, 0x2ea5532c2480?, 0x180?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553282058, {0x2ea5532a25e1?, 0x2ea55302c1c0?, 0x0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5532a25c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 118
	/goroot/src/net/http/server.go:738 +0xba

goroutine 89 [select, 2 minutes]:
net/http.(*persistConn).readLoop(0x2ea553032640)
	/goroot/src/net/http/transport.go:2621 +0xbdb
created by net/http.(*Transport).dialConn in goroutine 88
	/goroot/src/net/http/transport.go:2128 +0x1f92

goroutine 25 [chan receive, 2 minutes]:
github.com/maruel/panicparse/v2/cmd/panicweb/internal.URL2Handler({0xdfcf58, 0x2ea5531c80f0}, 0x0?)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:56 +0x1c5
net/http.HandlerFunc.ServeHTTP(0xe6a3a0?, {0xdfcf58?, 0x2ea5531c80f0?}, 0x769a9a?)
	/goroot/src/net/http/server.go:2362 +0x29
net/http.(*ServeMux).ServeHTTP(0x48e459?, {0xdfcf58, 0x2ea5531c80f0}, 0x2ea5531323c0)
	/goroot/src/net/http/server.go:2927 +0x1cf
net/http.serverHandler.ServeHTTP({0x2ea5531061c0?}, {0xdfcf58?, 0x2ea5531c80f0?}, 0x1?)
	/goroot/src/net/http/server.go:3440 +0x8e
net/http.(*conn).serve(0x2ea55310e480, {0xdfde00, 0x2ea553102120})
	/goroot/src/net/http/server.go:2161 +0x6dc
created by net/http.(*Server).Serve in goroutine 9
	/goroot/src/net/http/server.go:3608 +0x4fd

goroutine 90 [select, 2 minutes]:
net/http.(*persistConn).writeLoop(0x2ea553032640)
	/goroot/src/net/http/transport.go:2838 +0xe6
created by net/http.(*Transport).dialConn in goroutine 88
	/goroot/src/net/http/transport.go:2129 +0x1fee

goroutine 45 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda829f600, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553112180?, 0x2ea5531061e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553112180, {0x2ea5531061e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553112180, {0x2ea5531061e1?, 0x2ea55329a1b0?, 0xe?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea55310a030, {0x2ea5531061e1?, 0x7928e0?, 0x2ea5532a8dc0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea5531061c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 25
	/goroot/src/net/http/server.go:738 +0xba

goroutine 26 [IO wait, 2 minutes]:
internal/poll.runtime_pollWait(0x77bda829f800, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553066080?, 0x2ea553069000?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553066080, {0x2ea553069000, 0x1000, 0x1000})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553066080, {0x2ea553069000?, 0x2ea552f5dbb0?, 0x47?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553002028, {0x2ea553069000?, 0x42d0da?, 0x35?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*persistConn).Read(0x2ea553032640, {0x2ea553069000?, 0x2e0000000000?, 0x51417e?})
	/goroot/src/net/http/transport.go:2305 +0x47
bufio.(*Reader).Read(0x2ea55302e120, {0x2ea553041000, 0x800, 0xe8ce80?})
	/goroot/src/bufio/bufio.go:245 +0x193
io.(*LimitedReader).Read(0x2ea5531280a8, {0x2ea553041000?, 0xe8ce80?, 0x2ea552f5dd00?})
	/goroot/src/io/io.go:479 +0x43
net/http.(*body).readLocked(0x2ea553130280, {0x2ea553041000?, 0x10000000010?, 0x77bdf066aea8?})
	/goroot/src/net/http/transfer.go:864 +0x3b
net/http.(*body).Read(0x2ea552f5ddf8?, {0x2ea553041000?, 0x800?, 0x0?})
	/goroot/src/net/http/transfer.go:856 +0x109
net/http.(*bodyEOFSignal).Read(0x2ea553106280, {0x2ea553041000, 0x800, 0x800})
	/goroot/src/net/http/transport.go:3266 +0x13c
io.ReadAll({0xdf9950, 0x2ea553106280})
	/goroot/src/io/io.go:722 +0x10d
github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync.func1()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:28 +0x45
created by github.com/maruel/panicparse/v2/cmd/panicweb/internal.GetAsync in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/internal/internal.go:27 +0x105

goroutine 27 [syscall, 2 minutes]:
syscall.Syscall(0x23, 0x2ea55319c7c0, 0x2ea55319c7b0, 0x0)
	/goroot/src/syscall/syscall_linux.go:74 +0x25
golang.org/x/sys/unix.Nanosleep(0x2ea55319c648?, 0x2ea55319c790?)
	/gopath/pkg/mod/golang.org/x/sys@v0.50.0/unix/zsyscall_linux.go:1344 +0x45
main.sysHang(...)
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main_unix.go:14
main.main.func3()
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main.go:140 +0x46
created by main.main in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main.go:138 +0x733

goroutine 46 [chan receive, 2 minutes, locked to thread]:
main.(*writeHang).Write(0x2ea5531902b0, {0x7?, 0x7?, 0x21b?})
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main.go:167 +0x3c
github.com/mattn/go-colorable.(*NonColorable).Write(0x2ea5531902c0, {0x2ea5531820c0, 0x7, 0x7})
	/gopath/pkg/mod/github.com/mattn/go-colorable@v0.1.16/noncolorable.go:23 +0x1ad
created by main.main in goroutine 1
	/gopath/src/github.com/maruel/panicparse/cmd/panicweb/main.go:148 +0x8ce

goroutine 163 [IO wait]:
internal/poll.runtime_pollWait(0x77bda829f400, 0x72)
	/goroot/src/runtime/netpoll.go:351 +0x85
internal/poll.(*pollDesc).wait(0x2ea553066100?, 0x2ea55302c2e1?, 0x0)
	/goroot/src/internal/poll/fd_poll_runtime.go:84 +0x27
internal/poll.(*pollDesc).waitRead(...)
	/goroot/src/internal/poll/fd_poll_runtime.go:89
internal/poll.(*FD).Read(0x2ea553066100, {0x2ea55302c2e1, 0x1, 0x1})
	/goroot/src/internal/poll/fd_unix.go:170 +0x2a8
net.(*netFD).Read(0x2ea553066100, {0x2ea55302c2e1?, 0x0?, 0x0?})
	/goroot/src/net/fd_posix.go:68 +0x25
net.(*conn).Read(0x2ea553002010, {0x2ea55302c2e1?, 0x0?, 0x0?})
	/goroot/src/net/net.go:196 +0x45
net/http.(*connReader).backgroundRead(0x2ea55302c2c0)
	/goroot/src/net/http/server.go:742 +0x32
created by net/http.(*connReader).startBackgroundRead in goroutine 162
	/goroot/src/net/http/server.go:738 +0xba
`
