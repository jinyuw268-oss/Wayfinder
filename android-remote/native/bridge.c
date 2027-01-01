//go:build android && cgo

#include <jni.h>
#include <stdint.h>
#include <stdlib.h>
#include "_cgo_export.h"

static void wipe(void *p, size_t n) {
    volatile unsigned char *b = p;
    while (n--) *b++ = 0;
}

JNIEXPORT jbyteArray JNICALL
Java_org_wayfinder_remote_p0_TrustedSetupNative_exchange(JNIEnv *env, jobject self, jbyteArray input, jbyteArray password) {
    (void)self;
    if (!input || !password) return NULL;
    const jsize n = (*env)->GetArrayLength(env, input);
    const jsize size = (*env)->GetArrayLength(env, password);
    if (n < 1 || n > 4096 || size < 0 || size > 256) return NULL;
    unsigned char request[4096], secret[256];
    const int limit = 256 << 10;
    unsigned char *out = malloc(limit);
    if (!out) return NULL;
    jbyteArray result = NULL;
    (*env)->GetByteArrayRegion(env, input, 0, n, (jbyte*)request);
    if ((*env)->ExceptionCheck(env)) goto done;
    if (size > 0) {
        (*env)->GetByteArrayRegion(env, password, 0, size, (jbyte*)secret);
        if ((*env)->ExceptionCheck(env)) goto done;
        jbyte zeros[256] = {0};
        (*env)->SetByteArrayRegion(env, password, 0, size, zeros);
        if ((*env)->ExceptionCheck(env)) goto done;
    }
    int count = SetupExchange(request, n, secret, size, out, limit);
    if (count < 1 || count > limit) goto done;
    result = (*env)->NewByteArray(env, count);
    if (result) (*env)->SetByteArrayRegion(env, result, 0, count, (jbyte*)out);
done:
    wipe(request, sizeof request);
    wipe(secret, sizeof secret);
    wipe(out, limit);
    free(out);
    return result;
}

JNIEXPORT void JNICALL
Java_org_wayfinder_remote_p0_TrustedSetupNative_close(JNIEnv *env, jobject self, jlong handle) {
    (void)env;
    (void)self;
    SetupClose((int64_t)handle);
}
