part of '../main.dart';

class NyleApiClient {
  final SessionStore _sessionStore = SessionStore();
  static Future<String>? _pendingRefresh;

  static final String baseUrl = (() {
    const definedHost = String.fromEnvironment('API_HOST', defaultValue: '');
    if (definedHost.isNotEmpty) return definedHost;
    return 'https://nyle-pay.onrender.com';
  })();

  Future<void> requestEmailCode({
    required String fullName,
    required String email,
    required String password,
    required bool signup,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/auth/business-access/request'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({
        'fullName': fullName,
        'email': email,
        'password': password,
        'mode': signup ? 'signup' : 'signin',
      }),
    );
    _check(response);
  }

  Future<ApiSession> confirmEmailCode({
    required String email,
    required String code,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/auth/business-access/confirm'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'email': email, 'code': code}),
    );
    final json = _check(response);
    return ApiSession.fromJson(json['data'] as Map<String, dynamic>? ?? {});
  }

  Future<void> saveAppPin({required String token, required String pin}) async {
    if (token.isEmpty) return;
    final response = await http.post(
      Uri.parse('$baseUrl/api/app-pin/setup'),
      headers: await _headers(token),
      body: jsonEncode({'pin': pin}),
    );
    if (response.statusCode == 404 || response.statusCode == 403) {
      return;
    }
    _check(response);
  }

  Future<Map<String, dynamic>> initiateMpesaTopUp({
    required String token,
    required int userId,
    required String localPhone,
    required String amount,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/payments/deposit/mpesa'),
      headers: await _headers(token),
      body: jsonEncode({
        'userId': userId,
        'amount': amount,
        'currency': 'KSH',
        'method': 'MPESA',
        'mpesaNumber': _toKenyanMsisdn(localPhone),
      }),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  String _toKenyanMsisdn(String localPhone) {
    final digits = localPhone.replaceAll(RegExp(r'\D'), '');
    if (digits.length == 10 && digits.startsWith('0')) {
      return '254${digits.substring(1)}';
    }
    return digits;
  }

  Future<Map<String, dynamic>> initiateAirtelTopUp({
    required String token,
    required String localPhone,
    required String amount,
  }) {
    return executeRoute(
      token: token,
      sourceRail: 'AIRTEL_MONEY',
      destinationRail: 'NYLEPAY_WALLET',
      amount: amount,
      destination: {'phone': _toKenyanMsisdn(localPhone)},
      purpose: 'NylePay Airtel Money top up',
    );
  }

  Future<Map<String, dynamic>> initiateBankTopUp({
    required String token,
    required int userId,
    required String amount,
    required String bankCode,
    required String bankName,
    required String bankAccount,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/payments/deposit/bank'),
      headers: await _headers(token),
      body: jsonEncode({
        'userId': userId,
        'amount': amount,
        'currency': 'KSH',
        'method': 'BANK',
        'bankCode': bankCode,
        'bankName': bankName,
        'bankAccount': bankAccount,
        'accountName': '',
        'country': 'KE',
      }),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  Future<Map<String, dynamic>> executeRoute({
    required String token,
    required String sourceRail,
    required String destinationRail,
    required String amount,
    required Map<String, String> destination,
    String sourceAsset = 'KSH',
    String destinationAsset = 'KSH',
    String purpose = 'NylePay route',
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/routes/execute'),
      headers: await _headers(token),
      body: jsonEncode({
        'sourceRail': sourceRail,
        'destinationRail': destinationRail,
        'sourceAsset': sourceAsset,
        'destinationAsset': destinationAsset,
        'amount': amount,
        'country': 'KE',
        'purpose': purpose,
        'idempotencyKey': 'APP_${DateTime.now().millisecondsSinceEpoch}',
        'destination': destination,
      }),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  Future<Map<String, dynamic>> quoteRoute({
    required String token,
    required String sourceRail,
    required String destinationRail,
    required String amount,
    String sourceAsset = 'KSH',
    String destinationAsset = 'KSH',
    String country = 'KE',
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/routes/quote'),
      headers: await _headers(token),
      body: jsonEncode({
        'sourceRail': sourceRail,
        'destinationRail': destinationRail,
        'sourceAsset': sourceAsset,
        'destinationAsset': destinationAsset,
        'amount': amount,
        'country': country,
        'destination': <String, String>{},
      }),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  Future<Map<String, dynamic>> localPayment({
    required String token,
    required int userId,
    required String endpoint,
    required Map<String, dynamic> body,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/payments/local/$endpoint'),
      headers: await _headers(token),
      body: jsonEncode({'userId': userId, ...body}),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  Future<Map<String, dynamic>> visaTransfer({
    required String token,
    required int userId,
    required String method,
    required String recipientName,
    required String cardNumber,
    required String cvv,
    required String country,
    required String currency,
    required String amount,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/payments/visa/send'),
      headers: await _headers(token),
      body: jsonEncode({
        'userId': userId,
        'method': method,
        'recipientName': recipientName,
        'cardNumber': cardNumber,
        'cvv': cvv,
        'country': country,
        'currency': currency,
        'amount': amount,
      }),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  Future<Map<String, dynamic>> getTransaction({
    required String token,
    required Object transactionId,
  }) async {
    final response = await http.get(
      Uri.parse('$baseUrl/api/payments/transaction/$transactionId'),
      headers: await _headers(token),
    );
    final json = _check(response);
    return json['data'] as Map<String, dynamic>? ?? {};
  }

  Future<Map<String, String>> _headers(String token) async {
    final accessToken = token.isEmpty ? '' : await _freshAccessToken(token);
    return {
      'Content-Type': 'application/json',
      if (accessToken.isNotEmpty) 'Authorization': 'Bearer $accessToken',
    };
  }

  Future<String> _freshAccessToken(String fallbackToken) async {
    final stored = await _sessionStore.readApiTokens();
    final accessToken = stored['token']?.isNotEmpty == true
        ? stored['token']!
        : fallbackToken;
    final refreshToken = stored['refreshToken'] ?? '';
    if (!_expiresWithin(accessToken, const Duration(minutes: 1)) ||
        refreshToken.isEmpty) {
      return accessToken;
    }

    final pending = _pendingRefresh;
    if (pending != null) return pending;
    final refresh = _refreshAccessToken(refreshToken);
    _pendingRefresh = refresh;
    try {
      return await refresh;
    } finally {
      _pendingRefresh = null;
    }
  }

  Future<String> _refreshAccessToken(String refreshToken) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/auth/refresh-token'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'refreshToken': refreshToken}),
    );
    final json = _check(response);
    final data = json['data'] as Map<String, dynamic>? ?? {};
    final token = (data['accessToken'] ?? data['token'] ?? '').toString();
    final nextRefreshToken = (data['refreshToken'] ?? '').toString();
    if (token.isEmpty || nextRefreshToken.isEmpty) {
      throw const NyleApiException('Session refresh returned incomplete tokens.');
    }
    await _sessionStore.updateApiTokens(
      token: token,
      refreshToken: nextRefreshToken,
    );
    return token;
  }

  bool _expiresWithin(String token, Duration threshold) {
    final parts = token.split('.');
    if (parts.length != 3) return false;
    try {
      final payload = jsonDecode(
        utf8.decode(base64Url.decode(base64Url.normalize(parts[1]))),
      ) as Map<String, dynamic>;
      final expiresAt = int.tryParse(payload['exp']?.toString() ?? '');
      if (expiresAt == null) return false;
      final thresholdSeconds = threshold.inSeconds;
      return expiresAt <=
          DateTime.now().millisecondsSinceEpoch ~/ 1000 + thresholdSeconds;
    } on FormatException {
      return false;
    } on TypeError {
      return false;
    }
  }

  Map<String, dynamic> _check(http.Response response) {
    final body = response.body.isEmpty
        ? <String, dynamic>{}
        : jsonDecode(response.body) as Map<String, dynamic>;
    final ok =
        response.statusCode >= 200 &&
        response.statusCode < 300 &&
        body['success'] == true;
    if (!ok) {
      final url = response.request?.url.toString() ?? 'unknown URL';
      final preview = response.body.length > 600
          ? '${response.body.substring(0, 600)}...'
          : response.body;
      debugPrint(
        'Nyle API error ${response.statusCode} $url response=$preview',
      );
      throw NyleApiException(
        (body['message'] as String?) ?? 'Request failed. Please try again.',
        statusCode: response.statusCode,
      );
    }
    return body;
  }
}

class ApiSession {
  const ApiSession({
    required this.token,
    required this.refreshToken,
    required this.userId,
    required this.email,
    required this.fullName,
    required this.accountNumber,
    required this.emailVerified,
  });

  factory ApiSession.fromJson(Map<String, dynamic> json) {
    return ApiSession(
      token: (json['token'] ?? '').toString(),
      refreshToken: (json['refreshToken'] ?? '').toString(),
      userId: json['userId'] is int ? json['userId'] as int : null,
      email: (json['email'] ?? '').toString(),
      fullName: (json['fullName'] ?? '').toString(),
      accountNumber: (json['accountNumber'] ?? '').toString(),
      emailVerified: json['emailVerified'] == true,
    );
  }

  final String token;
  final String refreshToken;
  final int? userId;
  final String email;
  final String fullName;
  final String accountNumber;
  final bool emailVerified;
}

class NyleApiException implements Exception {
  const NyleApiException(this.message, {this.statusCode});

  final String message;
  final int? statusCode;
}
