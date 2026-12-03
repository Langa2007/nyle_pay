part of '../main.dart';

class SessionStore {
  static const _profileKey = 'nylepay.profile';
  static const _pinVerifierKey = 'nylepay.pinVerifier';
  static const _legacyPinKey = 'nylepay.pin';
  static const _biometricsKey = 'nylepay.biometrics';
  static const _lastSeenKey = 'nylepay.lastSeen';
  static const _maxIdleDays = 14;
  static const _secureStorage = FlutterSecureStorage();

  Future<SavedSession?> load() async {
    final prefs = await SharedPreferences.getInstance();
    var rawProfile = await _secureStorage.read(key: _profileKey);
    var rawPinVerifier = await _secureStorage.read(key: _pinVerifierKey);
    var biometricsEnabled = await _readSecureBool(_biometricsKey);

    final legacySecurePin = await _secureStorage.read(key: _legacyPinKey);
    if (rawPinVerifier == null &&
        legacySecurePin != null &&
        legacySecurePin.length == 4) {
      rawPinVerifier = LocalPinVerifier.fromPin(legacySecurePin).encoded;
      await _secureStorage.write(key: _pinVerifierKey, value: rawPinVerifier);
      await _secureStorage.delete(key: _legacyPinKey);
    }

    if (rawProfile == null || rawPinVerifier == null) {
      rawProfile = prefs.getString(_profileKey);
      final legacyPin = prefs.getString(_legacyPinKey);
      biometricsEnabled = prefs.getBool(_biometricsKey);

      if (rawProfile != null && legacyPin != null && legacyPin.length == 4) {
        rawPinVerifier = LocalPinVerifier.fromPin(legacyPin).encoded;
        await _writeSecureSession(
          rawProfile: rawProfile,
          pinVerifier: rawPinVerifier,
          biometricsEnabled: biometricsEnabled ?? true,
        );
        await _removeLegacySensitiveValues(prefs);
      }
    }

    final pinVerifier = rawPinVerifier == null
        ? null
        : LocalPinVerifier.tryParse(rawPinVerifier);
    if (rawProfile == null || pinVerifier == null) return null;

    final lastSeen = DateTime.tryParse(prefs.getString(_lastSeenKey) ?? '');
    if (lastSeen == null ||
        DateTime.now().difference(lastSeen).inDays >= _maxIdleDays) {
      await clear();
      return null;
    }

    final profileJson = jsonDecode(rawProfile) as Map<String, dynamic>;
    final profile = UserProfile.fromJson(profileJson);
    if (profile.token.isNotEmpty && profile.refreshToken.isEmpty) {
      await clear();
      return null;
    }
    return SavedSession(
      profile: profile,
      pinVerifier: pinVerifier,
      biometricsEnabled: biometricsEnabled ?? true,
    );
  }

  Future<Map<String, String>> readApiTokens() async {
    final rawProfile = await _secureStorage.read(key: _profileKey);
    if (rawProfile == null) return const {};
    final profile = UserProfile.fromJson(
      jsonDecode(rawProfile) as Map<String, dynamic>,
    );
    return {'token': profile.token, 'refreshToken': profile.refreshToken};
  }

  Future<void> updateApiTokens({
    required String token,
    required String refreshToken,
  }) async {
    final rawProfile = await _secureStorage.read(key: _profileKey);
    if (rawProfile == null) {
      throw StateError(
        'Cannot persist refreshed tokens without a saved session',
      );
    }
    final profileJson = jsonDecode(rawProfile) as Map<String, dynamic>;
    profileJson['token'] = token;
    profileJson['refreshToken'] = refreshToken;
    await _secureStorage.write(
      key: _profileKey,
      value: jsonEncode(profileJson),
    );
  }

  Future<SavedSession?> loadForEmail(String email) async {
    final session = await load();
    if (session == null) return null;
    if (session.profile.email.trim().toLowerCase() !=
        email.trim().toLowerCase()) {
      return null;
    }
    return session;
  }

  Future<void> save({
    required UserProfile profile,
    required LocalPinVerifier pinVerifier,
    required bool biometricsEnabled,
  }) async {
    final prefs = await SharedPreferences.getInstance();
    await _writeSecureSession(
      rawProfile: jsonEncode(profile.toJson()),
      pinVerifier: pinVerifier.encoded,
      biometricsEnabled: biometricsEnabled,
    );
    await _removeLegacySensitiveValues(prefs);
    await touch();
  }

  Future<void> touch() async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_lastSeenKey, DateTime.now().toIso8601String());
  }

  Future<void> clear() async {
    final prefs = await SharedPreferences.getInstance();
    await _secureStorage.delete(key: _profileKey);
    await _secureStorage.delete(key: _pinVerifierKey);
    await _secureStorage.delete(key: _legacyPinKey);
    await _secureStorage.delete(key: _biometricsKey);
    await _removeLegacySensitiveValues(prefs);
    await prefs.remove(_lastSeenKey);
  }

  Future<void> _writeSecureSession({
    required String rawProfile,
    required String pinVerifier,
    required bool biometricsEnabled,
  }) async {
    await _secureStorage.write(key: _profileKey, value: rawProfile);
    await _secureStorage.write(key: _pinVerifierKey, value: pinVerifier);
    await _secureStorage.write(
      key: _biometricsKey,
      value: biometricsEnabled.toString(),
    );
  }

  Future<bool?> _readSecureBool(String key) async {
    final value = await _secureStorage.read(key: key);
    if (value == null) return null;
    return value.toLowerCase() == 'true';
  }

  Future<void> _removeLegacySensitiveValues(SharedPreferences prefs) async {
    await prefs.remove(_profileKey);
    await prefs.remove(_legacyPinKey);
    await prefs.remove(_biometricsKey);
  }
}

class SavedSession {
  const SavedSession({
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
  });

  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;
}

class LocalPinVerifier {
  const LocalPinVerifier({
    required this.iterations,
    required this.salt,
    required this.hash,
  });

  factory LocalPinVerifier.fromPin(String pin) {
    final saltBytes = List<int>.generate(16, (_) => _secureRandom.nextInt(256));
    final salt = base64UrlEncode(saltBytes);
    return LocalPinVerifier(
      iterations: _defaultIterations,
      salt: salt,
      hash: _hashPin(pin: pin, salt: salt, iterations: _defaultIterations),
    );
  }

  static LocalPinVerifier? tryParse(String encoded) {
    final parts = encoded.split(r'$');
    if (parts.length != 4 || parts[0] != 'v1') return null;
    final iterations = int.tryParse(parts[1]);
    if (iterations == null || iterations < 1) return null;
    if (parts[2].isEmpty || parts[3].isEmpty) return null;
    return LocalPinVerifier(
      iterations: iterations,
      salt: parts[2],
      hash: parts[3],
    );
  }

  static final _secureRandom = Random.secure();
  static const _defaultIterations = 25000;

  final int iterations;
  final String salt;
  final String hash;

  String get encoded => 'v1\$$iterations\$$salt\$$hash';

  bool matches(String pin) {
    final candidate = _hashPin(pin: pin, salt: salt, iterations: iterations);
    return _constantTimeEquals(candidate, hash);
  }

  static String _hashPin({
    required String pin,
    required String salt,
    required int iterations,
  }) {
    List<int> bytes = utf8.encode('$salt:$pin');
    for (var i = 0; i < iterations; i++) {
      bytes = sha256.convert(bytes).bytes;
    }
    return base64UrlEncode(bytes);
  }

  static bool _constantTimeEquals(String a, String b) {
    final aBytes = utf8.encode(a);
    final bBytes = utf8.encode(b);
    var diff = aBytes.length ^ bBytes.length;
    final length = min(aBytes.length, bBytes.length);
    for (var i = 0; i < length; i++) {
      diff |= aBytes[i] ^ bBytes[i];
    }
    return diff == 0;
  }
}
