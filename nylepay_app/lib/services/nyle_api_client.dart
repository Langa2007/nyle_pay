part of '../main.dart';

class NyleApiClient {
  static const String baseUrl = 'https://nyle-pay.onrender.com';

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
      headers: {
        'Content-Type': 'application/json',
        'Authorization': 'Bearer $token',
      },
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
      headers: {
        'Content-Type': 'application/json',
        if (token.isNotEmpty) 'Authorization': 'Bearer $token',
      },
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

  Map<String, dynamic> _check(http.Response response) {
    final body = response.body.isEmpty
        ? <String, dynamic>{}
        : jsonDecode(response.body) as Map<String, dynamic>;
    final ok =
        response.statusCode >= 200 &&
        response.statusCode < 300 &&
        body['success'] == true;
    if (!ok) {
      throw NyleApiException(
        (body['message'] as String?) ?? 'Request failed. Please try again.',
      );
    }
    return body;
  }
}

class ApiSession {
  const ApiSession({
    required this.token,
    required this.userId,
    required this.email,
    required this.fullName,
    required this.accountNumber,
    required this.emailVerified,
  });

  factory ApiSession.fromJson(Map<String, dynamic> json) {
    return ApiSession(
      token: (json['token'] ?? '').toString(),
      userId: json['userId'] is int ? json['userId'] as int : null,
      email: (json['email'] ?? '').toString(),
      fullName: (json['fullName'] ?? '').toString(),
      accountNumber: (json['accountNumber'] ?? '').toString(),
      emailVerified: json['emailVerified'] == true,
    );
  }

  final String token;
  final int? userId;
  final String email;
  final String fullName;
  final String accountNumber;
  final bool emailVerified;
}

class NyleApiException implements Exception {
  const NyleApiException(this.message);

  final String message;
}
