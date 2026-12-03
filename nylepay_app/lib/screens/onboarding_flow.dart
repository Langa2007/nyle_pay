part of '../main.dart';

class OnboardingFlow extends StatefulWidget {
  const OnboardingFlow({super.key, required this.onComplete});

  final void Function(
    UserProfile profile,
    LocalPinVerifier pinVerifier,
    String? rawPin,
    bool biometrics,
  )
  onComplete;

  @override
  State<OnboardingFlow> createState() => _OnboardingFlowState();
}

class _OnboardingFlowState extends State<OnboardingFlow> {
  final _api = NyleApiClient();
  final _sessionStore = SessionStore();
  bool _loginMode = false;
  int _step = 0;
  bool _emailVerified = false;
  bool _biometrics = true;
  bool _busy = false;
  ApiSession? _pendingSession;

  final _nameController = TextEditingController();
  final _phoneController = TextEditingController();
  final _emailController = TextEditingController();
  final _passwordController = TextEditingController();
  final _confirmPasswordController = TextEditingController();
  final _emailCodeController = TextEditingController();
  final _pinController = TextEditingController();
  final _confirmPinController = TextEditingController();

  @override
  void dispose() {
    _nameController.dispose();
    _phoneController.dispose();
    _emailController.dispose();
    _passwordController.dispose();
    _confirmPasswordController.dispose();
    _emailCodeController.dispose();
    _pinController.dispose();
    _confirmPinController.dispose();
    super.dispose();
  }

  Future<void> _requestEmailCode() async {
    final email = _emailController.text.trim();
    final password = _passwordController.text;
    final name = _nameController.text.trim();

    if (email.isEmpty || password.isEmpty) {
      _showMessage('Enter your email and password.');
      return;
    }
    if (!_loginMode) {
      if (name.isEmpty) {
        _showMessage('Enter your full name.');
        return;
      }
      if (password.length < 8 ||
          !_hasUpperLowerNumberSymbol(password) ||
          password.toLowerCase().contains(
            name.split(RegExp(r'\s+')).first.toLowerCase(),
          )) {
        _showMessage(
          'Use 8+ characters with uppercase, lowercase, number, symbol, and not your first name.',
        );
        return;
      }
      if (password != _confirmPasswordController.text) {
        _showMessage('Passwords do not match.');
        return;
      }
    }

    await _runApiCall(() async {
      await _api.requestEmailCode(
        fullName: name,
        email: email,
        password: password,
        signup: !_loginMode,
      );
      setState(() {
        _emailVerified = false;
        _step = 1;
      });
      _showMessage('Email code sent.');
    });
  }

  Future<void> _confirmEmailCode() async {
    final email = _emailController.text.trim();
    final code = _emailCodeController.text.trim();
    if (code.length != 6) {
      _showMessage('Enter the 6 digit email code.');
      return;
    }

    await _runApiCall(() async {
      final session = await _api.confirmEmailCode(email: email, code: code);
      final savedSession = await _sessionStore.loadForEmail(email);
      if (savedSession != null) {
        final updatedProfile = savedSession.profile.copyWith(
          name: session.fullName.isNotEmpty ? session.fullName : null,
          email: session.email.isNotEmpty ? session.email : email,
          accountNumber: session.accountNumber.isNotEmpty
              ? session.accountNumber
              : null,
          token: session.token,
          refreshToken: session.refreshToken,
          userId: session.userId,
          kycLevel: 'Email confirmed',
        );
        widget.onComplete(
          updatedProfile,
          savedSession.pinVerifier,
          null,
          savedSession.biometricsEnabled,
        );
        return;
      }
      setState(() {
        _pendingSession = session;
        _emailVerified = true;
        _step = 2;
      });
      _showMessage('Email confirmed.');
    });
  }

  Future<void> _runApiCall(Future<void> Function() action) async {
    setState(() => _busy = true);
    try {
      await action();
    } on NyleApiException catch (error) {
      _showMessage(error.message);
    } catch (_) {
      _showMessage('Could not connect. Please try again.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  bool _hasUpperLowerNumberSymbol(String password) {
    return RegExp('[A-Z]').hasMatch(password) &&
        RegExp('[a-z]').hasMatch(password) &&
        RegExp(r'\d').hasMatch(password) &&
        RegExp(r'[^A-Za-z0-9]').hasMatch(password);
  }

  UserProfile _profileFromFields(String kycLevel) {
    final name = _nameController.text.trim().isEmpty
        ? (_pendingSession?.fullName ?? 'NylePay User')
        : _nameController.text.trim();
    final email = _emailController.text.trim().isEmpty
        ? (_pendingSession?.email ?? 'user@nylepay.co.ke')
        : _emailController.text.trim();
    final phone = _phoneController.text.trim().isEmpty
        ? '+254700000000'
        : _phoneController.text.trim();
    return UserProfile(
      name: name,
      email: email,
      phone: phone,
      accountNumber: _pendingSession?.accountNumber.isNotEmpty == true
          ? _pendingSession!.accountNumber
          : 'NPY84291350',
      kycLevel: kycLevel,
      biometricsEnabled: _biometrics,
      token: _pendingSession?.token ?? '',
      refreshToken: _pendingSession?.refreshToken ?? '',
      userId: _pendingSession?.userId,
    );
  }

  void _next() {
    if (_busy) return;
    if (_step == 0) {
      _requestEmailCode();
      return;
    }
    if (_step == 1) {
      _confirmEmailCode();
      return;
    }
    if (_step == 2) {
      final pin = _pinController.text.trim();
      final confirmPin = _confirmPinController.text.trim();
      if (pin.length != 4 || confirmPin.length != 4 || pin != confirmPin) {
        _showMessage('Enter matching 4 digit PINs.');
        return;
      }
      widget.onComplete(
        _profileFromFields('Email confirmed'),
        LocalPinVerifier.fromPin(pin),
        pin,
        _biometrics,
      );
      return;
    }
  }

  void _showMessage(String message) {
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text(message), behavior: SnackBarBehavior.floating),
    );
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(20),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const SizedBox(height: 20),
              const BrandLockup(),
              const SizedBox(height: 28),
              AuthModeSwitch(
                loginMode: _loginMode,
                onChanged: (loginMode) {
                  setState(() {
                    _loginMode = loginMode;
                    _step = 0;
                  });
                },
              ),
              const SizedBox(height: 22),
              Text(
                _stepTitle,
                style: const TextStyle(
                  color: NyleColors.ink,
                  fontSize: 34,
                  fontWeight: FontWeight.w800,
                  height: 1.05,
                ),
              ),
              const SizedBox(height: 10),
              Text(
                _stepCopy,
                style: const TextStyle(
                  color: NyleColors.slate,
                  fontSize: 16,
                  height: 1.5,
                ),
              ),
              const SizedBox(height: 24),
              StepDots(current: _step, total: 3),
              const SizedBox(height: 24),
              AnimatedSwitcher(
                duration: const Duration(milliseconds: 220),
                child: switch (_step) {
                  0 =>
                    _loginMode
                        ? _LoginStep(
                            key: const ValueKey('login'),
                            emailController: _emailController,
                            passwordController: _passwordController,
                          )
                        : _IdentityStep(
                            key: const ValueKey('identity'),
                            nameController: _nameController,
                            phoneController: _phoneController,
                            emailController: _emailController,
                            passwordController: _passwordController,
                            confirmPasswordController:
                                _confirmPasswordController,
                          ),
                  1 => _VerificationStep(
                    key: const ValueKey('verification'),
                    emailCodeController: _emailCodeController,
                    emailVerified: _emailVerified,
                  ),
                  _ => _PinStep(
                    key: const ValueKey('pin'),
                    pinController: _pinController,
                    confirmPinController: _confirmPinController,
                    biometrics: _biometrics,
                    onBiometricsChanged: (value) {
                      setState(() => _biometrics = value);
                    },
                    onUseDemoPin: () {
                      _pinController.text = '1234';
                      _confirmPinController.text = '1234';
                    },
                  ),
                },
              ),
              const SizedBox(height: 24),
              SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: _busy ? null : _next,
                  style: FilledButton.styleFrom(
                    minimumSize: const Size.fromHeight(56),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(10),
                    ),
                    backgroundColor: NyleColors.blue,
                  ),
                  child: Text(
                    _busy
                        ? 'Please wait...'
                        : _step == 0
                        ? (_loginMode
                              ? 'Login and send code'
                              : 'Send email code')
                        : _step == 1
                        ? 'Confirm email'
                        : 'Complete setup',
                  ),
                ),
              ),
              if (_step > 0)
                TextButton(
                  onPressed: () => setState(() => _step -= 1),
                  child: const Text('Back'),
                ),
            ],
          ),
        ),
      ),
    );
  }

  String get _stepTitle {
    if (_loginMode && _step == 0) return 'Login to your account.';
    return switch (_step) {
      0 => 'Create your NylePay access.',
      1 => 'Confirm your email.',
      _ => 'Set your 4 digit login PIN.',
    };
  }

  String get _stepCopy {
    if (_loginMode && _step == 0) {
      return 'Use your email and password. We will send a code before opening your account.';
    }
    return switch (_step) {
      0 =>
        'This app is for users moving money between M-Pesa, Airtel Money, banks, wallet, Paybill, Till, Pochi, and supported crypto balances.',
      1 => 'Enter the code sent to your email address.',
      _ =>
        'Your PIN becomes the daily login code. Fingerprint login can be enabled on supported devices.',
    };
  }
}

class AuthModeSwitch extends StatelessWidget {
  const AuthModeSwitch({
    super.key,
    required this.loginMode,
    required this.onChanged,
  });

  final bool loginMode;
  final ValueChanged<bool> onChanged;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(4),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: NyleColors.border),
      ),
      child: Row(
        children: [
          Expanded(
            child: _ModeButton(
              label: 'Register',
              selected: !loginMode,
              onTap: () => onChanged(false),
            ),
          ),
          Expanded(
            child: _ModeButton(
              label: 'Login',
              selected: loginMode,
              onTap: () => onChanged(true),
            ),
          ),
        ],
      ),
    );
  }
}

class _ModeButton extends StatelessWidget {
  const _ModeButton({
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      borderRadius: BorderRadius.circular(8),
      onTap: onTap,
      child: AnimatedContainer(
        duration: const Duration(milliseconds: 160),
        height: 42,
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: selected ? NyleColors.blue : Colors.transparent,
          borderRadius: BorderRadius.circular(8),
        ),
        child: Text(
          label,
          style: TextStyle(
            color: selected ? Colors.white : NyleColors.slate,
            fontWeight: FontWeight.w900,
          ),
        ),
      ),
    );
  }
}

class _IdentityStep extends StatelessWidget {
  const _IdentityStep({
    super.key,
    required this.nameController,
    required this.phoneController,
    required this.emailController,
    required this.passwordController,
    required this.confirmPasswordController,
  });

  final TextEditingController nameController;
  final TextEditingController phoneController;
  final TextEditingController emailController;
  final TextEditingController passwordController;
  final TextEditingController confirmPasswordController;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        children: [
          NyleTextField(
            controller: nameController,
            label: 'Full name',
            icon: Icons.person_outline,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: phoneController,
            label: 'Phone number',
            icon: Icons.phone_iphone,
            keyboardType: TextInputType.phone,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: emailController,
            label: 'Email address',
            icon: Icons.mail_outline,
            keyboardType: TextInputType.emailAddress,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: passwordController,
            label: 'Password',
            icon: Icons.lock_outline,
            obscureText: true,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: confirmPasswordController,
            label: 'Confirm password',
            icon: Icons.lock_reset_outlined,
            obscureText: true,
          ),
        ],
      ),
    );
  }
}

class _LoginStep extends StatelessWidget {
  const _LoginStep({
    super.key,
    required this.emailController,
    required this.passwordController,
  });

  final TextEditingController emailController;
  final TextEditingController passwordController;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          NyleTextField(
            controller: emailController,
            label: 'Email address',
            icon: Icons.mail_outline,
            keyboardType: TextInputType.emailAddress,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: passwordController,
            label: 'Password',
            icon: Icons.lock_outline,
            obscureText: true,
          ),
        ],
      ),
    );
  }
}

class _VerificationStep extends StatelessWidget {
  const _VerificationStep({
    super.key,
    required this.emailCodeController,
    required this.emailVerified,
  });

  final TextEditingController emailCodeController;
  final bool emailVerified;

  @override
  Widget build(BuildContext context) {
    return Column(
      children: [
        VerifyCard(
          title: 'Email verification',
          subtitle: 'Enter the code sent to your inbox.',
          controller: emailCodeController,
          verified: emailVerified,
          icon: Icons.mark_email_read_outlined,
        ),
      ],
    );
  }
}

class _PinStep extends StatelessWidget {
  const _PinStep({
    super.key,
    required this.pinController,
    required this.confirmPinController,
    required this.biometrics,
    required this.onBiometricsChanged,
    required this.onUseDemoPin,
  });

  final TextEditingController pinController;
  final TextEditingController confirmPinController;
  final bool biometrics;
  final ValueChanged<bool> onBiometricsChanged;
  final VoidCallback onUseDemoPin;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        children: [
          NyleTextField(
            controller: pinController,
            label: '4 digit PIN',
            icon: Icons.pin_outlined,
            obscureText: true,
            maxLength: 4,
            keyboardType: TextInputType.number,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: confirmPinController,
            label: 'Confirm PIN',
            icon: Icons.lock_outline,
            obscureText: true,
            maxLength: 4,
            keyboardType: TextInputType.number,
          ),
          const SizedBox(height: 16),
          Container(
            padding: const EdgeInsets.all(14),
            decoration: BoxDecoration(
              color: NyleColors.blueSoft,
              borderRadius: BorderRadius.circular(10),
              border: Border.all(color: NyleColors.blueBorder),
            ),
            child: SwitchListTile(
              value: biometrics,
              onChanged: onBiometricsChanged,
              dense: true,
              contentPadding: EdgeInsets.zero,
              secondary: const Icon(Icons.fingerprint, color: NyleColors.blue),
              title: const Text(
                'Use fingerprint login',
                style: TextStyle(fontWeight: FontWeight.w700),
              ),
              subtitle: const Text('Mocked for now, ready for native wiring.'),
            ),
          ),
          const SizedBox(height: 12),
          SizedBox(
            width: double.infinity,
            child: OutlinedButton.icon(
              onPressed: onUseDemoPin,
              icon: const Icon(Icons.pin_outlined),
              label: const Text('Use demo PIN 1234'),
            ),
          ),
        ],
      ),
    );
  }
}
