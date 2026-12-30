package org.wayfinder.remote.p0

import java.io.IOException
import java.net.URI
import java.security.MessageDigest
import java.security.SecureRandom
import java.time.Instant
import okhttp3.FormBody
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okio.Buffer
import org.json.JSONArray
import org.json.JSONObject

private const val JSON_LIMIT = 32 * 1024
private val random = SecureRandom()
private fun secret(): String = ByteArray(32).also(random::nextBytes).url64()

internal fun pkce(verifier: String): String = sha256(verifier.toByteArray(Charsets.US_ASCII)).url64()

internal class Token private constructor(private val access: String, val refresh: String?, val exp: Instant) {
    fun authorize(request: Request.Builder): Request.Builder {
        if (Instant.now().isAfter(exp.minusSeconds(2))) throw LoginFailure(FailureLabel.TOKEN_EXPIRED, FailureKind.ACCESS_REJECTED)
        return request.header("Authorization", "Bearer " + access)
    }

    override fun toString(): String = "[redacted access grant]"

    companion object {
        fun from(response: JSONObject, oldRefresh: String? = null): Token {
            val access = response.optString("access_token")
            val t = response.optString("token_type")
            val ttl = response.optLong("expires_in", -1)
            val refresh = response.optString("refresh_token").ifEmpty { oldRefresh }
            if (!t.equals("Bearer", true) || ttl !in 3..86_400L || !bearer(access) ||
                refresh != null && !bearer(refresh)) throw LoginFailure(FailureLabel.TOKEN_RESPONSE)
            return Token(access, refresh, Instant.now().plusSeconds(ttl))
        }

        private fun bearer(x: String): Boolean =
            x.isNotEmpty() && x.length <= 8192 && x.all { it.code in 33..126 }
    }
}

internal data class Metadata(val authorization: URI, val token: URI, val register: URI?, val resource: URI)
internal class Pending(
    val binding: Binding, val metadata: Metadata, val clientId: String, val verifier: String,
    val state: String, val expiresAt: Instant, val browser: URI,
    val requestedClientId: String = clientId
) {
    override fun toString(): String = "[redacted pending authorization]"
}

internal class OAuth(private val http: OkHttpClient) {
    fun start(binding: Binding, suppliedClientId: String): Pending {
        val discoveryPath = "/.well-known/oauth-authorization-server"
        val discoveryStage = FailureLabel.DISCOVERY
        fun read(origin: URI) =
            json(Request.Builder().url(origin.resolve(discoveryPath).toString()).build(),discoveryStage)
        val j = try { read(binding.origin) } catch (_: LoginFailure) { read(binding.issuer) }
        if (!binding.matchesIssuer(j.optString("issuer")) ||
            !arrayContains(j.optJSONArray("code_challenge_methods_supported"), "S256") ||
            !arrayContains(j.optJSONArray("grant_types_supported"), "authorization_code") ||
            !arrayContains(j.optJSONArray("token_endpoint_auth_methods_supported"), "none")) {
            throw LoginFailure(FailureLabel.ISSUER_CHECK)
        }
        val protectedResource = discoverResource(binding)
        val metadata = try {
            Metadata(
                binding.approved(URI(j.getString("authorization_endpoint"))),
                binding.approved(URI(j.getString("token_endpoint"))),
                j.optString("registration_endpoint").takeIf(String::isNotBlank)?.let { binding.approved(URI(it)) },
                protectedResource
            )
        } catch (_: Exception) {
            throw LoginFailure(FailureLabel.ENDPOINT)
        }
        val id = if (suppliedClientId.isNotBlank()) suppliedClientId else register(metadata)
        if (id.isEmpty() || id.length > 256 || id.any { it.code !in 33..126 }) {
            throw LoginFailure(FailureLabel.CLIENT_ID)
        }
        // The documented Cloudflare parser requires an alphanumeric first character.
        val verifier = (1..8).asSequence().map { secret() }.firstOrNull { pkce(it).first().isLetterOrDigit() }
            ?: throw LoginFailure(FailureLabel.PKCE)
        val state = secret()
        val url = metadata.authorization.toString().toHttpUrl().newBuilder()
        if (metadata.authorization.rawQuery != null) throw LoginFailure(FailureLabel.AUTH_QUERY)
        url.addQueryParameter("response_type","code").addQueryParameter("client_id", id)
            .addQueryParameter("redirect_uri", CALLBACK).addQueryParameter("state", state)
            .addQueryParameter("code_challenge_method", "S256").addQueryParameter("code_challenge", pkce(verifier))
            .addQueryParameter("resource", metadata.resource.toString())
        return Pending(binding,metadata,id,verifier,state,Instant.now().plusSeconds(600),url.build().toUri(),suppliedClientId)
    }

    private fun discoverResource(binding: Binding): URI {
        val path = "/.well-known/cloudflare-access-protected-resource/"
        val j = try {
            json(Request.Builder().url(binding.origin.resolve(path).toString()).build(),FailureLabel.PROTECTED_READ)
        } catch (_: LoginFailure) {
            // Older discovery endpoints need not publish this variant. Retain the fixed session resource.
            return binding.resource
        }
        try {
            val servers = j.optJSONArray("authorization_servers")
            if (servers?.length() != 1 || !binding.matchesIssuer(servers.getString(0))) {
                throw LoginFailure(FailureLabel.RESOURCE_ISSUER)
            }
            return binding.oauthResource(URI(j.getString("resource")))
        } catch (e: LoginFailure) { throw e }
        catch (_: Exception) { throw LoginFailure(FailureLabel.RESOURCE_ORIGIN) }
    }

    private fun register(metadata: Metadata): String {
        val u = metadata.register ?: throw LoginFailure(FailureLabel.CLIENT_MISSING)
        val body = JSONObject().put("client_name","Wayfinder Remote")
            .put("redirect_uris",JSONArray().put(CALLBACK))
            .put("grant_types",JSONArray().put("authorization_code").put("refresh_token"))
            .put("response_types",JSONArray().put("code")).put("token_endpoint_auth_method","none")
            .put("resource",metadata.resource.toString())
        val j = json(Request.Builder().url(u.toString())
            .post(body.toString().toRequestBody("application/json".toMediaType())).build(), FailureLabel.CLIENT_REGISTRATION)
        val redirects = j.optJSONArray("redirect_uris")
        if (j.optString("token_endpoint_auth_method") != "none" || !j.optString("client_secret").isEmpty() ||
            redirects?.length()!=1 || redirects.optString(0)!=CALLBACK) {
            throw LoginFailure(FailureLabel.REGISTERED_CLIENT)
        }
        return j.optString("client_id")
    }

    fun redeem(pending: Pending, returned: URI): Token {
        val code = callbackCode(pending, returned, Instant.now())
        val form = FormBody.Builder().add("grant_type","authorization_code")
            .add("client_id",pending.clientId).add("redirect_uri",CALLBACK)
            .add("code",code).add("code_verifier",pending.verifier)
            .add("resource",pending.metadata.resource.toString())
        return Token.from(json(Request.Builder().url(pending.metadata.token.toString()).post(form.build()).build(), FailureLabel.CODE_EXCHANGE))
    }

    fun refresh(metadata: Metadata, clientId: String, token: Token): Token {
        val old = token.refresh ?: throw LoginFailure(FailureLabel.NO_REFRESH)
        return refreshApproved(metadata,clientId,old)
    }

    fun refreshSaved(profile:SavedRemoteBinding):Token {
        profile.binding.approved(profile.metadata.token)
        profile.binding.oauthResource(profile.metadata.resource)
        return refreshApproved(profile.metadata,profile.client,profile.refresh)
    }

    private fun refreshApproved(metadata:Metadata,clientId:String,old:String):Token {
        if(old.length !in 1..8192 || old.any { it.code !in 33..126 })throw LoginFailure(FailureLabel.REFRESH_INVALID)
        val form = FormBody.Builder().add("grant_type","refresh_token").add("client_id",clientId)
            .add("refresh_token",old).add("resource",metadata.resource.toString())
        return Token.from(json(Request.Builder().url(metadata.token.toString()).post(form.build()).build(), FailureLabel.REFRESH_DENIED),old)
    }

    private fun json(req: Request, stage: FailureLabel): JSONObject = try {
        http.newCall(req).execute().use { r ->
            if (!r.isSuccessful) throw LoginFailure(stage, oauthFailureKind(r.code))
            val source = (r.body ?: throw LoginFailure(stage)).source()
            val raw = Buffer()
            while (raw.size <= JSON_LIMIT) {
                if (source.read(raw, minOf(4096L, JSON_LIMIT + 1L - raw.size)) == -1L) break
            }
            if (raw.size > JSON_LIMIT) throw LoginFailure(stage)
            JSONObject(raw.readUtf8())
        }
    } catch (failure: LoginFailure) {
        throw failure
    } catch (_: IOException) {
        throw LoginFailure(FailureLabel.OAUTH_NETWORK, FailureKind.NETWORK, detail = stage)
    } catch (_: Exception) {
        throw LoginFailure(stage)
    }

    private fun oauthFailureKind(status: Int) = when (status) {
        400, 401, 403 -> FailureKind.ACCESS_REJECTED
        429, in 500..599 -> FailureKind.SERVICE_UNAVAILABLE
        else -> FailureKind.OTHER
    }
}

private fun arrayContains(j: JSONArray?, expected: String): Boolean =
    j != null && (0 until j.length()).any { j.optString(it) == expected }

internal fun matchesAppCallbackAddress(u: URI): Boolean =
    u.scheme == BuildConfig.APPLICATION_ID && u.rawAuthority == "access" && u.rawPath == "/callback" &&
        u.rawFragment == null

internal fun callbackCode(p: Pending,u: URI, now: Instant): String {
    // Accept only the registered URI. Reject any duplicate query parameter.
    if (!matchesAppCallbackAddress(u) || !now.isBefore(p.expiresAt)) throw LoginFailure(FailureLabel.CALLBACK_EXPIRED)
    val params = mutableMapOf<String,String>()
    val query = u.rawQuery ?: throw LoginFailure(FailureLabel.CALLBACK_MISSING)
    if (query.length > 8192) throw LoginFailure(FailureLabel.CALLBACK_TOO_LARGE)
    for (part in query.split("&")) {
        val item = part.split("=",limit=2)
        if (item.size != 2 || !item[0].matches(Regex("[A-Za-z_]+")) || params.containsKey(item[0])) {
            throw LoginFailure(FailureLabel.CALLBACK_FORMAT)
        }
        try {
            params[item[0]] = java.net.URLDecoder.decode(item[1], Charsets.UTF_8.name())
        } catch (_: Exception) {
            throw LoginFailure(FailureLabel.CALLBACK_FORMAT)
        }
    }
    val state = params["state"] ?: throw LoginFailure(FailureLabel.CALLBACK_STATE)
    if (!MessageDigest.isEqual(state.toByteArray(Charsets.UTF_8),p.state.toByteArray(Charsets.UTF_8))) {
        throw LoginFailure(FailureLabel.CALLBACK_MISMATCH)
    }
    if (params["error"] != null) throw LoginFailure(FailureLabel.CALLBACK_DECLINED)
    if (params["iss"]?.let { !p.binding.matchesIssuer(it) } == true) throw LoginFailure(FailureLabel.CALLBACK_ISSUER)
    return params["code"]?.takeIf { it.isNotBlank() && it.length<=4096 && it.all { c -> c.code in 33..126 } }
        ?: throw LoginFailure(FailureLabel.CALLBACK_CODE)
}
