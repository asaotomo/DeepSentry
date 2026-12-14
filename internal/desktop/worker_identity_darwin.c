//go:build darwin && cgo && deepsentry_macos

#include <Security/Security.h>
#include <unistd.h>

// Compare the running code's unique hash, not just a bundle identifier or
// a path that could have been replaced during an upgrade.
static CFDataRef running_hash(SecCodeRef code) {
    CFDictionaryRef info = NULL;
    if (SecCodeCheckValidity(code, kSecCSDefaultFlags, NULL) != errSecSuccess ||
        SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSDefaultFlags, &info) != errSecSuccess)
        return NULL;
    CFDataRef hash = CFDictionaryGetValue(info, kSecCodeInfoUnique);
    if (hash && CFGetTypeID(hash) == CFDataGetTypeID() && CFDataGetLength(hash) > 0)
        CFRetain(hash);
    else
        hash = NULL;
    CFRelease(info);
    return hash;
}

int ds_same_parent_code(int expected) {
    if (expected <= 1 || getppid() != expected) return 0;
    CFNumberRef pid = CFNumberCreate(NULL, kCFNumberIntType, &expected);
    if (!pid) return 0;
    const void *keys[] = { kSecGuestAttributePid }, *values[] = { pid };
    CFDictionaryRef attrs = CFDictionaryCreate(NULL, keys, values, 1,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFRelease(pid);
    if (!attrs) return 0;
    SecCodeRef parent = NULL, child = NULL;
    int ok = 0;
    if (SecCodeCopyGuestWithAttributes(NULL, attrs, kSecCSDefaultFlags, &parent) == errSecSuccess &&
        SecCodeCopySelf(kSecCSDefaultFlags, &child) == errSecSuccess) {
        CFDataRef a = running_hash(parent), b = running_hash(child);
        ok = a && b && CFEqual(a, b);
        if (a) CFRelease(a);
        if (b) CFRelease(b);
    }
    if (child) CFRelease(child);
    if (parent) CFRelease(parent);
    CFRelease(attrs);
    return ok && getppid() == expected;
}
