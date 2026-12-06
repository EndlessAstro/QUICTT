package com.endlessastro.quictt.policy

import com.endlessastro.quictt.data.AppSettings
import com.endlessastro.quictt.vk.VkSpecCodec
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PolicySuiteTest {

    @Test
    fun wifiAutoPauseMatchesQuotedTrustedSsid() {
        val policy = WifiAutoPausePolicy(
            trustedSsids = WifiAutoPausePolicy.parseSsidList("\"HomeNet_5G\", OfficeWiFi"),
            enabled = true
        )
        assertEquals(WifiPauseDecision.PAUSED_ON_TRUSTED_WIFI, policy.evaluate(true, "\"HomeNet_5G\""))
        assertEquals(WifiPauseDecision.ACTIVE, policy.evaluate(true, "CoffeeShop"))
        assertEquals(WifiPauseDecision.ACTIVE, policy.evaluate(true, "<unknown ssid>"))
        assertEquals(WifiPauseDecision.ACTIVE, policy.evaluate(false, "HomeNet_5G"))
    }

    @Test
    fun physicalNetworkTrackerPrioritizesWifiAndTracksHandoff() {
        val policy = WifiAutoPausePolicy(setOf("HomeRouter"), enabled = true)
        val tracker = PhysicalNetworkTracker(policy)

        val t1 = tracker.onAvailable(1L, PhysicalTransport.CELLULAR)
        assertTrue(t1.shouldNotifyEngine)
        assertEquals(PhysicalTransport.CELLULAR, t1.snapshot.transport)
        assertEquals(WifiPauseDecision.ACTIVE, t1.pauseDecision)

        // Wi-Fi comes up -> preferred over Cellular, triggers trusted Wi-Fi pause
        val t2 = tracker.onAvailable(2L, PhysicalTransport.WIFI, "\"HomeRouter\"")
        assertTrue(t2.shouldNotifyEngine)
        assertEquals(PhysicalTransport.WIFI, t2.snapshot.transport)
        assertEquals(WifiPauseDecision.PAUSED_ON_TRUSTED_WIFI, t2.pauseDecision)

        // Wi-Fi lost -> falls back to Cellular and resumes
        val t3 = tracker.onLost(2L)
        assertTrue(t3.shouldNotifyEngine)
        assertEquals(PhysicalTransport.CELLULAR, t3.snapshot.transport)
        assertEquals(WifiPauseDecision.ACTIVE, t3.pauseDecision)

        // Cellular lost -> offline
        val t4 = tracker.onLost(1L)
        assertTrue(t4.shouldNotifyEngine)
        assertFalse(t4.snapshot.available)
    }

    @Test
    fun recoveryPoliciesBackoffAndReset() {
        val tun = TunRecoveryPolicy(baseDelayMs = 1000L, maxDelayMs = 10_000L, maxAttemptsBeforeCooldown = 3)
        assertEquals(1000L, tun.nextDelayMs())
        assertEquals(2000L, tun.nextDelayMs())
        assertEquals(4000L, tun.nextDelayMs())
        assertTrue(tun.shouldEnterLongCooldown())
        tun.reset()
        assertFalse(tun.shouldEnterLongCooldown())
        assertEquals(1000L, tun.nextDelayMs())

        val worker = WorkerRecoveryPolicy(maxRapidRestarts = 4, windowMs = 60_000L, backoffBaseMs = 500L)
        assertEquals(0L, worker.recordRestartAndGetDelayMs(1_000L))
        assertEquals(500L, worker.recordRestartAndGetDelayMs(2_000L))
        assertEquals(1000L, worker.recordRestartAndGetDelayMs(3_000L))
        // After window expires, burst resets cleanly
        assertEquals(0L, worker.recordRestartAndGetDelayMs(70_000L))
    }

    @Test
    fun profileUriRoundTripDomainAndValidation() {
        val prof = QuicttProfile(
            name = "Home Router",
            host = "myrouter.example.org",
            port = 56000,
            token = "client-token-01",
            obfsKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
            certPin = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
            mode = "auto",
            mtu = 1280,
            dns = listOf("10.77.0.1"),
            turnStreams = 6
        )
        val uri = ProfileUriParser.encode(prof)
        val decoded = ProfileUriParser.decode(uri).getOrThrow()
        assertEquals(prof, decoded)

        assertTrue(ProfileUriParser.decode("https://example.org").isFailure)
        assertTrue(ProfileUriParser.decode(uri).map { it.copy(mtu = 900) }.mapCatching {
            ProfileUriParser.validate(it)
        }.isFailure)
    }

    @Test
    fun profileVkAcceptsOnlyTeamsMarker() {
        val base = QuicttProfile(
            name = "VK Router",
            host = "myrouter.example.org",
            token = "client-token-01",
            obfsKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
            certPin = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
            mode = "turn",
            vk = VkSpecCodec.TEAMS
        )
        val decoded = ProfileUriParser.decode(ProfileUriParser.encode(base)).getOrThrow()
        assertEquals(VkSpecCodec.TEAMS, decoded.vk)

        // VK disabled anonymous call joins: links, hashes and tokens are gone.
        for (bad in listOf(
            "https://vk.com/call/join/abc123",
            "abc123",
            "https://vk.com/call/join/abc123\nhttps://vk.com/call/join/def456",
            "vkteams\nhttps://vk.com/call/join/abc123",
            "abc123\naccess_token=vk1.a.secret",
            "https://example.org/not-a-call"
        )) {
            assertTrue(
                "\"$bad\" must be rejected",
                runCatching { ProfileUriParser.encode(base.copy(vk = bad)) }.isFailure
            )
        }
    }

    @Test
    fun bootstrapDnsPresetResolvesExpectedIps() {
        assertEquals("", AppSettings(bootstrapDnsPreset = "system").resolvedBootstrapDnsIp())
        assertEquals("77.88.8.8", AppSettings(bootstrapDnsPreset = "yandex").resolvedBootstrapDnsIp())
        assertEquals("1.1.1.1", AppSettings(bootstrapDnsPreset = "cloudflare").resolvedBootstrapDnsIp())
        assertEquals("8.8.8.8", AppSettings(bootstrapDnsPreset = "google").resolvedBootstrapDnsIp())
    }

    @Test
    fun turnSourceParserDetectsAllFormatsAndShorthand() {
        assertEquals(TurnSourceKind.EMPTY, TurnSourceParser.parse("   ").kind)

        val direct = TurnSourceParser.parse("turn://u:p@203.0.113.10:3478\n203.0.113.11:3478:alice:secret")
        assertEquals(TurnSourceKind.DIRECT_URIS, direct.kind)
        assertEquals(
            "turn://u:p@203.0.113.10:3478\nturn://alice:secret@203.0.113.11:3478",
            direct.normalized
        )

        val jsonObj = TurnSourceParser.parse("""{"iceServers":[{"urls":["turn:203.0.113.10:3478"]}]}""")
        assertEquals(TurnSourceKind.INLINE_JSON, jsonObj.kind)

        val http = TurnSourceParser.parse("https://example.org/api/turn-credentials")
        assertEquals(TurnSourceKind.HTTP_ENDPOINT, http.kind)
        assertEquals("https://example.org/api/turn-credentials", http.normalized)

        val cp = TurnSourceParser.parse("content://org.example.turnprovider/credentials")
        assertEquals(TurnSourceKind.CONTENT_PROVIDER, cp.kind)
        assertEquals("org.example.turnprovider", cp.normalized)

        assertEquals(TurnSourceKind.UNKNOWN, TurnSourceParser.parse("just some random text").kind)

        // The VK Teams marker is not a TURN payload: it must behave like an
        // empty field so the client falls back to the profile / VK Teams.
        assertEquals(TurnSourceKind.EMPTY, TurnSourceParser.parse(VkSpecCodec.teamsJson()).kind)
        assertEquals(TurnSourceKind.EMPTY, TurnSourceParser.parse("{}").kind)
        assertEquals(TurnSourceKind.EMPTY, TurnSourceParser.parse("[]").kind)
    }

    @Test
    fun appSettingsMigratesLegacyTurnFieldsToUnifiedSource() {
        assertEquals(
            "turn://u:p@203.0.113.10:3478",
            AppSettings(turnSource = "turn://u:p@203.0.113.10:3478", turnUris = "old").effectiveTurnSource()
        )
        assertEquals(
            "turn://legacy:p@203.0.113.10:3478",
            AppSettings(turnUris = "turn://legacy:p@203.0.113.10:3478").effectiveTurnSource()
        )
        assertEquals(
            "https://example.org/turn",
            AppSettings(turnProviderUrl = "https://example.org/turn").effectiveTurnSource()
        )
        assertEquals(
            "content://com.example.turn/credentials",
            AppSettings(externalTurnAuthority = "com.example.turn").effectiveTurnSource()
        )
    }
}
