# Go core (gomobile) entry points.
-keep class go.** { *; }
-keep class com.endlessastro.quictt.core.** { *; }
-dontwarn go.**
-dontwarn com.endlessastro.quictt.core.**

# androidx.security:security-crypto:1.1.0 pulls Tink. Tink references
# compile-time annotation types (errorprone/javax.annotation) that are not
# packaged into the APK, so R8 reports them as missing classes.
-dontwarn com.google.errorprone.annotations.**
-dontwarn javax.annotation.**

# Tink instantiates key managers and primitives reflectively.
-keep class com.google.crypto.tink.** { *; }
-dontwarn com.google.crypto.tink.**
