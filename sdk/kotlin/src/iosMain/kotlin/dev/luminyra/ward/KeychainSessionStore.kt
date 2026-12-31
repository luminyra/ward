@file:OptIn(ExperimentalForeignApi::class, BetaInteropApi::class)

package dev.luminyra.ward

import kotlinx.cinterop.BetaInteropApi
import kotlinx.cinterop.ExperimentalForeignApi
import kotlinx.cinterop.addressOf
import kotlinx.cinterop.alloc
import kotlinx.cinterop.convert
import kotlinx.cinterop.memScoped
import kotlinx.cinterop.ptr
import kotlinx.cinterop.usePinned
import kotlinx.cinterop.value
import kotlinx.io.IOException
import platform.CoreFoundation.*
import platform.Foundation.CFBridgingRelease
import platform.Foundation.CFBridgingRetain
import platform.Foundation.NSData
import platform.Foundation.create
import platform.Security.*
import platform.darwin.OSStatus
import platform.posix.memcpy

/**
 * Keeps the session in the keychain, readable after the first unlock and on this device
 * only. Failures are [IOException]s that name the `OSStatus`.
 */
class KeychainSessionStore(
    private val service: String = "dev.luminyra.ward.session",
    private val accessGroup: String? = null,
) : WardSessionStore {
    override fun load(scope: String): ByteArray? = memScoped {
        val found = alloc<CFTypeRefVar>()
        val status = item(scope, { put(kSecReturnData, kCFBooleanTrue) }) { SecItemCopyMatching(it, found.ptr) }
        if (status == errSecItemNotFound) return null
        check(status)
        (CFBridgingRelease(found.value) as NSData).toByteArray()
    }

    override fun save(scope: String, value: ByteArray) {
        val content: CFMutableDictionaryRef?.() -> Unit = {
            putObject(kSecValueData, value.data())
            put(kSecAttrAccessible, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly)
        }
        val status = item(scope) { item -> dictionary(content) { SecItemUpdate(item, it) } }
        check(if (status == errSecItemNotFound) item(scope, content) { SecItemAdd(it, null) } else status)
    }

    override fun delete(scope: String) {
        val status = item(scope) { SecItemDelete(it) }
        if (status != errSecItemNotFound) check(status)
    }

    private fun item(
        scope: String,
        more: CFMutableDictionaryRef?.() -> Unit = {},
        use: (CFDictionaryRef?) -> OSStatus,
    ): OSStatus = dictionary({
        put(kSecClass, kSecClassGenericPassword)
        putObject(kSecAttrService, service)
        putObject(kSecAttrAccount, scope)
        accessGroup?.let { putObject(kSecAttrAccessGroup, it) }
        more()
    }, use)

    private fun check(status: OSStatus) {
        if (status != errSecSuccess) throw IOException("Keychain failed with OSStatus $status")
    }
}

private fun dictionary(fill: CFMutableDictionaryRef?.() -> Unit, use: (CFDictionaryRef?) -> OSStatus): OSStatus {
    val dictionary = CFDictionaryCreateMutable(null, 0, kCFTypeDictionaryKeyCallBacks.ptr, kCFTypeDictionaryValueCallBacks.ptr)
    try {
        dictionary.fill()
        return use(dictionary)
    } finally {
        CFRelease(dictionary)
    }
}

private fun CFMutableDictionaryRef?.put(key: CFStringRef?, value: CFTypeRef?) = CFDictionarySetValue(this, key, value)

private fun CFMutableDictionaryRef?.putObject(key: CFStringRef?, value: Any) {
    val retained = CFBridgingRetain(value)
    put(key, retained)
    CFRelease(retained)
}

private fun ByteArray.data(): NSData =
    if (isEmpty()) NSData() else usePinned { NSData.create(bytes = it.addressOf(0), length = size.convert()) }

private fun NSData.toByteArray(): ByteArray = ByteArray(length.toInt()).also { target ->
    if (target.isNotEmpty()) target.usePinned { memcpy(it.addressOf(0), bytes, length) }
}
