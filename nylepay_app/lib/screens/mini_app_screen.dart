part of '../main.dart';

class MiniAppScreen extends StatefulWidget {
  const MiniAppScreen({
    super.key,
    required this.title,
    required this.pinVerifier,
    required this.biometricsEnabled,
    this.profile,
  });

  final String title;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;
  final UserProfile? profile;

  @override
  State<MiniAppScreen> createState() => _MiniAppScreenState();
}

class _MiniAppScreenState extends State<MiniAppScreen> {
  final _api = NyleApiClient();
  String _payLocalRail = 'PAYBILL';
  String _sendRail = 'MPESA';
  String _topUpRail = 'MPESA';
  final String _visaRail = 'VISA_DIRECT';
  _BankOption? _selectedBank;
  bool _updatingBankText = false;
  bool _busy = false;
  bool _feeLoading = false;
  _FeeQuote? _feeQuote;
  String? _feeError;
  Map<String, dynamic>? _bankTopUpResult;
  Timer? _feeDebounce;
  int _feeRequestId = 0;
  final _sourceController = TextEditingController();
  final _destinationController = TextEditingController();
  final _topUpPhoneController = TextEditingController();
  final _businessNumberController = TextEditingController();
  final _accountNumberController = TextEditingController();
  final _bankSearchController = TextEditingController();
  final _bankAccountController = TextEditingController();
  final _recipientNameController = TextEditingController();
  final _cardNumberController = TextEditingController();
  final _cardCvvController = TextEditingController();
  final _countryController = TextEditingController();
  final _currencyController = TextEditingController(text: 'USD');
  final _amountController = TextEditingController();

  @override
  void initState() {
    super.initState();
    _amountController.addListener(_scheduleFeeQuote);
    _currencyController.addListener(_scheduleFeeQuote);
    _bankAccountController.addListener(_clearBankTopUpResult);
    _bankSearchController.addListener(() {
      if (!mounted || _updatingBankText) return;
      setState(() {
        if (_selectedBank != null &&
            _bankSearchController.text != _selectedBank!.name) {
          _selectedBank = null;
        }
        _bankTopUpResult = null;
      });
    });
  }

  @override
  void dispose() {
    _feeDebounce?.cancel();
    _sourceController.dispose();
    _destinationController.dispose();
    _topUpPhoneController.dispose();
    _businessNumberController.dispose();
    _accountNumberController.dispose();
    _bankSearchController.dispose();
    _bankAccountController.dispose();
    _recipientNameController.dispose();
    _cardNumberController.dispose();
    _cardCvvController.dispose();
    _countryController.dispose();
    _currencyController.dispose();
    _amountController.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final app = miniApps.firstWhere(
      (item) => item.title == widget.title,
      orElse: () => MiniApp(
        title: widget.title,
        subtitle: widget.title == 'NylePay Pay'
            ? 'Pay subscriptions and online merchants from wallet'
            : 'NylePay workflow',
        icon: widget.title == 'NylePay Pay'
            ? Icons.payments_outlined
            : Icons.apps_outlined,
        color: widget.title == 'NylePay Pay'
            ? const Color(0xFF7C3AED)
            : NyleColors.blue,
      ),
    );

    return Scaffold(
      appBar: AppBar(title: Text(app.title)),
      body: ListView(
        padding: const EdgeInsets.all(18),
        children: [
          Container(
            padding: const EdgeInsets.all(18),
            decoration: BoxDecoration(
              color: app.color,
              borderRadius: BorderRadius.circular(14),
            ),
            child: Row(
              children: [
                Icon(app.icon, color: Colors.white, size: 34),
                const SizedBox(width: 14),
                Expanded(
                  child: Text(
                    app.subtitle,
                    style: const TextStyle(
                      color: Colors.white,
                      fontSize: 18,
                      fontWeight: FontWeight.w800,
                      height: 1.25,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 16),
          app.title == 'Pay Local'
              ? _PayLocalForm(
                  rail: _payLocalRail,
                  profile: widget.profile,
                  destinationController: _destinationController,
                  businessNumberController: _businessNumberController,
                  accountNumberController: _accountNumberController,
                  amountController: _amountController,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  busy: _busy,
                  onRailChanged: (value) {
                    setState(() {
                      _payLocalRail = value;
                      _destinationController.clear();
                      _businessNumberController.clear();
                      _accountNumberController.clear();
                    });
                    _scheduleFeeQuote();
                  },
                  onSubmit: _submitPayLocal,
                )
              : app.title == 'Top Up'
              ? _TopUpForm(
                  rail: _topUpRail,
                  busy: _busy,
                  profile: widget.profile,
                  phoneController: _topUpPhoneController,
                  bankSearchController: _bankSearchController,
                  bankAccountController: _bankAccountController,
                  amountController: _amountController,
                  selectedBank: _selectedBank,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  bankTopUpResult: _bankTopUpResult,
                  onRailChanged: (value) {
                    setState(() {
                      _topUpRail = value;
                      _topUpPhoneController.clear();
                      _bankSearchController.clear();
                      _bankAccountController.clear();
                      _selectedBank = null;
                      _bankTopUpResult = null;
                    });
                    _scheduleFeeQuote();
                  },
                  onBankSelected: (bank) {
                    setState(() {
                      _selectedBank = bank;
                      _bankTopUpResult = null;
                    });
                    _updatingBankText = true;
                    _bankSearchController.text = bank.name;
                    _bankSearchController.selection = TextSelection.collapsed(
                      offset: bank.name.length,
                    );
                    _updatingBankText = false;
                  },
                  onSubmit: _submitTopUp,
                )
              : app.title == 'Send'
              ? _SendMobileMoneyForm(
                  rail: _sendRail,
                  profile: widget.profile,
                  destinationController: _destinationController,
                  amountController: _amountController,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  busy: _busy,
                  onRailChanged: (value) {
                    setState(() {
                      _sendRail = value;
                      _destinationController.clear();
                    });
                    _scheduleFeeQuote();
                  },
                  onSubmit: _submitSendMobileMoney,
                )
              : app.title == 'Move Money'
              ? _MoveMoneyBankForm(
                  profile: widget.profile,
                  bankSearchController: _bankSearchController,
                  bankAccountController: _bankAccountController,
                  amountController: _amountController,
                  selectedBank: _selectedBank,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  busy: _busy,
                  onBankSelected: (bank) {
                    setState(() {
                      _selectedBank = bank;
                    });
                    _updatingBankText = true;
                    _bankSearchController.text = bank.name;
                    _bankSearchController.selection = TextSelection.collapsed(
                      offset: bank.name.length,
                    );
                    _updatingBankText = false;
                    _scheduleFeeQuote();
                  },
                  onSubmit: _submitMoveMoneyToBank,
                )
              : app.title == 'Cards'
              ? _VisaForm(
                  profile: widget.profile,
                  recipientNameController: _recipientNameController,
                  cardNumberController: _cardNumberController,
                  cardCvvController: _cardCvvController,
                  countryController: _countryController,
                  currencyController: _currencyController,
                  amountController: _amountController,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  busy: _busy,
                  onSubmit: _submitVisaTransfer,
                )
              : app.title == 'NylePay Pay'
              ? _NylePayPayForm(
                  profile: widget.profile,
                  merchantController: _recipientNameController,
                  referenceController: _destinationController,
                  currencyController: _currencyController,
                  amountController: _amountController,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  busy: _busy,
                  onSubmit: _submitNylePayPay,
                )
              : app.title == 'PayPal'
              ? _PayPalForm(
                  profile: widget.profile,
                  emailController: _destinationController,
                  currencyController: _currencyController,
                  amountController: _amountController,
                  feeQuote: _feeQuote,
                  feeLoading: _feeLoading,
                  feeError: _feeError,
                  busy: _busy,
                  onSubmit: _submitPayPal,
                )
              : _GenericMiniAppForm(
                  sourceLabel: _sourceLabel(app.title),
                  destinationLabel: _destinationLabel(app.title),
                  sourceController: _sourceController,
                  destinationController: _destinationController,
                  amountController: _amountController,
                  busy: _busy,
                  onSubmit: _submitGeneric,
                ),
          const SizedBox(height: 16),
          const NyleCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'What happens next',
                  style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
                ),
                SizedBox(height: 12),
                BehaviorLine(
                  title: 'Cost appears automatically',
                  body:
                      'NylePay shows fee, speed, steps, and final amount after you enter the amount.',
                ),
                BehaviorLine(
                  title: 'Confirm with PIN',
                  body:
                      'The app asks for PIN or fingerprint before sending money.',
                ),
                BehaviorLine(
                  title: 'Track every transfer',
                  body: 'Each transfer gets a timeline from start to arrival.',
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  Future<void> _submitGeneric() async {
    if (_sourceController.text.trim().isEmpty ||
        _destinationController.text.trim().isEmpty ||
        _amountController.text.trim().isEmpty) {
      _showSnack('Fill in the transfer details first.');
      return;
    }
    if (!await _confirmTransaction()) return;
    _showSnack('Request authenticated. This mini app will be connected next.');
  }

  void _scheduleFeeQuote() {
    if (mounted && _topUpRail == 'BANK' && _bankTopUpResult != null) {
      setState(() => _bankTopUpResult = null);
    }
    _feeDebounce?.cancel();
    _feeDebounce = Timer(const Duration(milliseconds: 450), _refreshFeeQuote);
  }

  void _clearBankTopUpResult() {
    if (!mounted || _topUpRail != 'BANK' || _bankTopUpResult == null) return;
    setState(() => _bankTopUpResult = null);
  }

  Future<void> _refreshFeeQuote() async {
    final route = _feeRoute();
    final amount = _amountController.text.trim();
    final token = widget.profile?.token ?? '';
    final requestId = ++_feeRequestId;

    if (route == null || amount.isEmpty || !_isAmountAtLeast(amount, 1)) {
      if (!mounted) return;
      setState(() {
        _feeQuote = null;
        _feeError = null;
        _feeLoading = false;
      });
      return;
    }

    setState(() {
      _feeLoading = true;
      _feeError = null;
    });

    try {
      final result = await _api.quoteRoute(
        token: token,
        sourceRail: route.sourceRail,
        destinationRail: route.destinationRail,
        sourceAsset: route.sourceAsset,
        destinationAsset: route.destinationAsset,
        amount: amount,
      );
      if (!mounted || requestId != _feeRequestId) return;
      setState(() {
        _feeQuote = _FeeQuote.fromJson(result);
        _feeLoading = false;
      });
    } on NyleApiException catch (error) {
      debugPrint(
        'Fee quote failed status=${error.statusCode} route=${route.sourceRail}_TO_${route.destinationRail} amount=$amount message=${error.message}',
      );
      if (!mounted || requestId != _feeRequestId) return;
      setState(() {
        _feeQuote = null;
        _feeLoading = false;
        _feeError = error.statusCode == 403
            ? 'Transaction cost is blocked by the server. Please try again after backend redeploy.'
            : 'Transaction cost is not available right now.';
      });
    } catch (error) {
      debugPrint(
        'Fee quote failed route=${route.sourceRail}_TO_${route.destinationRail} amount=$amount error=$error',
      );
      if (!mounted || requestId != _feeRequestId) return;
      setState(() {
        _feeQuote = null;
        _feeLoading = false;
        _feeError = 'Transaction cost is not available right now.';
      });
    }
  }

  _FeeRoute? _feeRoute() {
    return switch (widget.title) {
      'Top Up' => _FeeRoute(
        sourceRail: _topUpRail == 'AIRTEL' ? 'AIRTEL_MONEY' : _topUpRail,
        destinationRail: 'NYLEPAY_WALLET',
      ),
      'Send' => _FeeRoute(
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: _sendRail == 'AIRTEL' ? 'AIRTEL_MONEY' : 'MPESA',
      ),
      'Move Money' => const _FeeRoute(
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'BANK',
      ),
      'Pay Local' => _FeeRoute(
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: _payLocalFeeRail(),
      ),
      'Cards' => _FeeRoute(
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'VISA',
        sourceAsset: _feeCurrency(),
        destinationAsset: _feeCurrency(),
      ),
      'NylePay Pay' => _FeeRoute(
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'MERCHANT',
        sourceAsset: _feeCurrency(),
        destinationAsset: _feeCurrency(),
      ),
      'PayPal' => _FeeRoute(
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'PAYPAL',
        sourceAsset: _feeCurrency(),
        destinationAsset: _feeCurrency(),
      ),
      _ => null,
    };
  }

  String _payLocalFeeRail() {
    return switch (_payLocalRail) {
      'SEND_MONEY' => 'MPESA',
      _ => _payLocalRail,
    };
  }

  String _feeCurrency() {
    final value = _currencyController.text.trim().toUpperCase();
    if (value.isEmpty) return 'KSH';
    return value == 'KES' ? 'KSH' : value;
  }

  Future<void> _submitPayLocal() async {
    final amount = _amountController.text.trim();
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final session = _requireSession();
    final hasDestination = _payLocalRail == 'PAYBILL'
        ? _businessNumberController.text.trim().isNotEmpty &&
              _accountNumberController.text.trim().isNotEmpty
        : _destinationController.text.trim().isNotEmpty;

    if (accountNumber.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Complete KYC to receive your official NylePay account first.',
          ),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (_isPhoneRail(_payLocalRail) &&
        !_isExactDigits(_destinationController.text, _phoneNumberLength)) {
      _showSnack('Enter a $_phoneNumberLength digit phone number.');
      return;
    }

    if (_payLocalRail == 'TILL' &&
        !_isDigitsInRange(_destinationController.text, 5, 7)) {
      _showSnack('Enter a valid till number.');
      return;
    }

    if (_payLocalRail == 'PAYBILL' &&
        !_isDigitsInRange(_businessNumberController.text, 5, 8)) {
      _showSnack('Enter a valid business number.');
      return;
    }

    if (amount.isEmpty || !hasDestination) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Fill in the payment details first.'),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }
    if (session == null) return;
    if (!await _confirmTransaction()) return;

    final endpoint = switch (_payLocalRail) {
      'PAYBILL' => 'paybill',
      'TILL' => 'till',
      'POCHI' => 'pochi',
      'SEND_MONEY' => 'send',
      _ => 'paybill',
    };
    final body = <String, dynamic>{
      'paymentType': _payLocalRail == 'SEND_MONEY' ? 'SEND' : _payLocalRail,
      'amount': amount,
      'description': 'NylePay ${_railLabel(_payLocalRail)} payment',
      if (_payLocalRail == 'PAYBILL') ...{
        'paybillNumber': _businessNumberController.text.trim(),
        'accountNumber': _accountNumberController.text.trim(),
      },
      if (_payLocalRail == 'TILL')
        'tillNumber': _destinationController.text.trim(),
      if (_isPhoneRail(_payLocalRail))
        'recipientPhone': _destinationController.text.trim(),
    };
    await _runSubmit(
      () => _api.localPayment(
        token: session.token,
        userId: session.userId,
        endpoint: endpoint,
        body: body,
      ),
    );
  }

  Future<void> _submitTopUp() async {
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final userId = widget.profile?.userId;
    final token = widget.profile?.token ?? '';
    final amount = _amountController.text.trim();

    if (accountNumber.isEmpty) {
      _showSnack(
        'Complete KYC to receive your official NylePay account first.',
      );
      return;
    }
    if (amount.isEmpty) {
      _showSnack('Enter the amount.');
      return;
    }
    if (!_isAmountAtLeast(amount, 10)) {
      _showSnack('Minimum top up is KES 10.');
      return;
    }

    if (_topUpRail == 'MPESA') {
      final phone = _topUpPhoneController.text.trim();
      if (!_isExactDigits(phone, _phoneNumberLength) ||
          !phone.startsWith('07')) {
        _showSnack('Enter a valid $_phoneNumberLength digit M-Pesa number.');
        return;
      }
      if (userId == null) {
        _showSnack('Login again to continue.');
        return;
      }

      if (!await _confirmTransaction()) return;
      setState(() => _busy = true);
      try {
        final result = await _api.initiateMpesaTopUp(
          token: token,
          userId: userId,
          localPhone: phone,
          amount: amount,
        );
        if (!mounted) return;
        _showSnack('M-Pesa request sent. Check your phone to finish.');
        await _watchTopUpStatus(token: token, result: result);
      } on NyleApiException catch (error) {
        if (mounted) _showSnack(error.message);
      } catch (_) {
        if (mounted) _showSnack('Could not start M-Pesa top up.');
      } finally {
        if (mounted) setState(() => _busy = false);
      }
      return;
    }

    if (_topUpRail == 'AIRTEL') {
      final phone = _topUpPhoneController.text.trim();
      if (!_isExactDigits(phone, _phoneNumberLength) ||
          !phone.startsWith('0')) {
        _showSnack('Enter a valid $_phoneNumberLength digit phone number.');
        return;
      }
      if (token.isEmpty) {
        _showSnack('Login again to continue.');
        return;
      }
      if (!await _confirmTransaction()) return;
      await _runSubmit(
        () => _api.initiateAirtelTopUp(
          token: token,
          localPhone: phone,
          amount: amount,
        ),
        onResult: (result) => _watchTopUpStatus(
          token: token,
          result: result,
          failureMessage:
              'Airtel Money top up was not completed. Your NylePay account was not credited.',
        ),
      );
      return;
    }

    if (_selectedBank == null ||
        !_isDigitsInRange(
          _bankAccountController.text,
          _bankAccountMinLength,
          _bankAccountMaxLength,
        )) {
      _showSnack('Choose a supported bank and enter a valid account number.');
      return;
    }
    if (userId == null || token.isEmpty) {
      _showSnack('Login again to continue.');
      return;
    }
    await _runSubmit(
      () => _api.initiateBankTopUp(
        token: token,
        userId: userId,
        amount: amount,
        bankCode: _selectedBank!.code,
        bankName: _selectedBank!.name,
        bankAccount: _bankAccountController.text.trim(),
      ),
      onResult: (result) async {
        setState(() => _bankTopUpResult = result);
      },
    );
    return;
  }

  Future<void> _submitSendMobileMoney() async {
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final recipient = _destinationController.text.trim();
    final amount = _amountController.text.trim();
    final session = _requireSession();

    if (accountNumber.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Complete KYC to receive your official NylePay account first.',
          ),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (recipient.isEmpty || amount.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Enter recipient mobile number and amount.'),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (!_isExactDigits(recipient, _phoneNumberLength)) {
      _showSnack('Enter a $_phoneNumberLength digit phone number.');
      return;
    }

    if (session == null) return;
    if (!await _confirmTransaction()) return;
    if (_sendRail == 'MPESA') {
      await _runSubmit(
        () => _api.localPayment(
          token: session.token,
          userId: session.userId,
          endpoint: 'send',
          body: {
            'paymentType': 'SEND',
            'amount': amount,
            'recipientPhone': recipient,
            'description': 'NylePay send money',
          },
        ),
      );
      return;
    }
    await _runSubmit(
      () => _api.executeRoute(
        token: session.token,
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'AIRTEL_MONEY',
        amount: amount,
        destination: {'phone': recipient},
        purpose: 'NylePay Airtel Money send',
      ),
    );
  }

  Future<void> _submitMoveMoneyToBank() async {
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final destinationAccount = _bankAccountController.text.trim();
    final amount = _amountController.text.trim();
    final session = _requireSession();

    if (accountNumber.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Complete KYC to receive your official NylePay account first.',
          ),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (_selectedBank == null || destinationAccount.isEmpty || amount.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Choose a supported bank, account number, and amount.'),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (!_isDigitsInRange(
      destinationAccount,
      _bankAccountMinLength,
      _bankAccountMaxLength,
    )) {
      _showSnack(
        'Enter a valid bank account number ($_bankAccountMinLength-$_bankAccountMaxLength digits).',
      );
      return;
    }

    if (session == null) return;
    if (!await _confirmTransaction()) return;
    await _runSubmit(
      () => _api.executeRoute(
        token: session.token,
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'BANK',
        amount: amount,
        destination: {
          'accountNumber': destinationAccount,
          'bankCode': _selectedBank!.code,
          'country': 'KE',
          'accountName': '',
        },
        purpose: 'NylePay bank transfer',
      ),
    );
  }

  Future<void> _submitVisaTransfer() async {
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final recipientName = _recipientNameController.text.trim();
    final cardNumber = _cardNumberController.text.trim();
    final cvv = _cardCvvController.text.trim();
    final country = _countryController.text.trim();
    final currency = _currencyController.text.trim();
    final amount = _amountController.text.trim();
    final session = _requireSession();

    if (accountNumber.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Complete KYC to receive your official NylePay account first.',
          ),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (recipientName.isEmpty ||
        cardNumber.isEmpty ||
        cvv.isEmpty ||
        country.isEmpty ||
        currency.isEmpty ||
        amount.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Enter recipient, card, CVV, country, currency, and amount.',
          ),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (!_isExactDigits(cardNumber, _visaCardLength)) {
      _showSnack('Enter a $_visaCardLength digit Visa card number.');
      return;
    }
    if (!_isDigitsInRange(cvv, _cardCvvMinLength, _cardCvvMaxLength)) {
      _showSnack('Enter a valid card CVV.');
      return;
    }

    if (session == null) return;
    if (!await _confirmTransaction()) return;
    await _runSubmit(
      () => _api.visaTransfer(
        token: session.token,
        userId: session.userId,
        method: _visaRail,
        recipientName: recipientName,
        cardNumber: cardNumber,
        cvv: cvv,
        country: country,
        currency: currency,
        amount: amount,
      ),
    );
  }

  Future<void> _submitNylePayPay() async {
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final merchantName = _recipientNameController.text.trim();
    final reference = _destinationController.text.trim();
    final currency = _currencyController.text.trim();
    final amount = _amountController.text.trim();
    final session = _requireSession();

    if (accountNumber.isEmpty) {
      _showSnack(
        'Complete KYC to receive your official NylePay account first.',
      );
      return;
    }

    if (merchantName.isEmpty ||
        reference.isEmpty ||
        currency.isEmpty ||
        amount.isEmpty) {
      _showSnack('Enter merchant, reference, currency, and amount.');
      return;
    }

    if (session == null) return;
    if (!await _confirmTransaction()) return;
    await _runSubmit(
      () => _api.executeRoute(
        token: session.token,
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'MERCHANT',
        amount: amount,
        sourceAsset: _feeCurrency(),
        destinationAsset: _feeCurrency(),
        destination: {
          'merchantName': merchantName,
          'merchantReference': reference,
          'paymentMethod': 'NYLEPAY',
        },
        purpose: 'NylePay Pay $merchantName',
      ),
    );
  }

  Future<void> _submitPayPal() async {
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final email = _destinationController.text.trim();
    final currency = _currencyController.text.trim();
    final amount = _amountController.text.trim();
    final session = _requireSession();

    if (accountNumber.isEmpty) {
      _showSnack(
        'Complete KYC to receive your official NylePay account first.',
      );
      return;
    }

    if (email.isEmpty || currency.isEmpty || amount.isEmpty) {
      _showSnack('Enter PayPal email, currency, and amount.');
      return;
    }

    if (!_isValidEmail(email)) {
      _showSnack('Enter a valid PayPal email address.');
      return;
    }

    if (session == null) return;
    if (!await _confirmTransaction()) return;
    await _runSubmit(
      () => _api.executeRoute(
        token: session.token,
        sourceRail: 'NYLEPAY_WALLET',
        destinationRail: 'PAYPAL',
        amount: amount,
        sourceAsset: _feeCurrency(),
        destinationAsset: _feeCurrency(),
        destination: {'email': email},
        purpose: 'NylePay PayPal payout',
      ),
    );
  }

  _ApiUserSession? _requireSession() {
    final userId = widget.profile?.userId;
    final token = widget.profile?.token ?? '';
    if (userId == null || token.isEmpty) {
      _showSnack('Login again to continue.');
      return null;
    }
    return _ApiUserSession(userId: userId, token: token);
  }

  Future<bool> _confirmTransaction() async {
    final confirmed = await showModalBottomSheet<bool>(
      context: context,
      isScrollControlled: true,
      useSafeArea: true,
      builder: (context) => _TransactionAuthSheet(
        pinVerifier: widget.pinVerifier,
        biometricsEnabled: widget.biometricsEnabled,
      ),
    );

    return confirmed == true;
  }

  Future<void> _runSubmit(
    Future<Map<String, dynamic>> Function() action, {
    Future<void> Function(Map<String, dynamic> result)? onResult,
  }) async {
    setState(() => _busy = true);
    try {
      final result = await action();
      if (!mounted) return;
      _showSnack(_friendlyRequestMessage(result));
      if (onResult != null) {
        await onResult(result);
      }
    } on NyleApiException catch (error) {
      if (mounted) _showSnack(error.message);
    } catch (_) {
      if (mounted) _showSnack('Could not complete the request.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _watchTopUpStatus({
    required String token,
    required Map<String, dynamic> result,
    String successMessage =
        'Top up received. Your NylePay account has been credited.',
    String failureMessage =
        'Top up was not completed. Your NylePay account was not credited.',
    String waitingMessage =
        'Top up is still waiting for confirmation. We will update your balance once it clears.',
  }) async {
    final transactionId = result['transactionId'];
    if (transactionId == null) return;

    final immediateStatus = _transactionStatusFrom(result);
    final immediateMessage = _topUpStatusMessage(
      immediateStatus,
      successMessage: successMessage,
      failureMessage: failureMessage,
    );
    if (immediateMessage != null) {
      _showSnack(immediateMessage);
      return;
    }

    for (var attempt = 0; attempt < 20; attempt++) {
      await Future<void>.delayed(const Duration(seconds: 3));
      if (!mounted) return;

      try {
        final data = await _api.getTransaction(
          token: token,
          transactionId: transactionId,
        );
        final transaction = data['transaction'] as Map<String, dynamic>?;
        final status = _transactionStatusFrom(transaction ?? data);
        final statusMessage = _topUpStatusMessage(
          status,
          successMessage: successMessage,
          failureMessage: failureMessage,
        );

        if (statusMessage != null) {
          _showSnack(statusMessage);
          return;
        }
      } catch (_) {
        if (mounted) {
          _showSnack(
            'We could not refresh the top up status right now. Your NylePay account will update after confirmation.',
          );
        }
        return;
      }
    }

    if (mounted) {
      _showSnack(waitingMessage);
    }
  }

  String _transactionStatusFrom(Map<String, dynamic> value) {
    return (value['status'] ?? value['transactionStatus'] ?? '')
        .toString()
        .toUpperCase();
  }

  String? _topUpStatusMessage(
    String status, {
    required String successMessage,
    required String failureMessage,
  }) {
    if (status == 'COMPLETED') {
      return successMessage;
    }
    if (status == 'FAILED' || status == 'EXPIRED' || status == 'CANCELLED') {
      return failureMessage;
    }
    return null;
  }

  String _friendlyRequestMessage(Map<String, dynamic> result) {
    final status = _transactionStatusFrom(result);
    final message = (result['message'] ?? '').toString();

    if (status == 'COMPLETED') {
      return 'Done. Your NylePay account has been updated.';
    }
    if (status == 'FAILED' || status == 'EXPIRED' || status == 'CANCELLED') {
      return 'This request was not completed. No money was moved.';
    }
    if (result.containsKey('bankDetails')) {
      final reference = (result['reference'] ?? '').toString();
      return reference.isEmpty
          ? 'Bank top up created. Use the bank details shown to complete it.'
          : 'Bank top up created. Use reference $reference when paying.';
    }
    if (status == 'PENDING' ||
        status == 'PROCESSING' ||
        status == 'INTAKE_INITIATED') {
      return 'Request sent to NylePay. We will update your account after confirmation.';
    }
    return message.isEmpty ? 'Request sent to NylePay.' : message;
  }

  void _showSnack(String message) {
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text(message), behavior: SnackBarBehavior.floating),
    );
  }

  String _sourceLabel(String title) {
    if (title.contains('Top')) return 'Top up from';
    if (title.contains('Pay')) return 'Pay from';
    if (title.contains('Crypto')) return 'Crypto source';
    return 'From';
  }

  String _destinationLabel(String title) {
    if (title.contains('Top')) return 'NylePay wallet';
    if (title.contains('Pay')) return 'Till, Paybill, or Pochi details';
    if (title.contains('Crypto')) {
      return 'M-Pesa, Airtel Money, bank, or wallet';
    }
    return 'To';
  }
}

class _GenericMiniAppForm extends StatelessWidget {
  const _GenericMiniAppForm({
    required this.sourceLabel,
    required this.destinationLabel,
    required this.sourceController,
    required this.destinationController,
    required this.amountController,
    required this.busy,
    required this.onSubmit,
  });

  final String sourceLabel;
  final String destinationLabel;
  final TextEditingController sourceController;
  final TextEditingController destinationController;
  final TextEditingController amountController;
  final bool busy;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'Transfer details',
            style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: sourceController,
            label: sourceLabel,
            icon: Icons.input,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: destinationController,
            label: destinationLabel,
            icon: Icons.outbox_outlined,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
            inputFormatters: _digitsOnly(_amountMaxLength),
          ),
          const SizedBox(height: 16),
          _SendButton(busy: busy, onPressed: onSubmit),
        ],
      ),
    );
  }
}

class _ApiUserSession {
  const _ApiUserSession({required this.userId, required this.token});

  final int userId;
  final String token;
}

class _FeeRoute {
  const _FeeRoute({
    required this.sourceRail,
    required this.destinationRail,
    this.sourceAsset = 'KSH',
    this.destinationAsset = 'KSH',
  });

  final String sourceRail;
  final String destinationRail;
  final String sourceAsset;
  final String destinationAsset;
}

class _FeeQuote {
  const _FeeQuote({
    required this.currency,
    required this.baseFee,
    required this.exciseDuty,
    required this.vat,
    required this.totalFee,
    required this.totalDebit,
    required this.policy,
  });

  factory _FeeQuote.fromJson(Map<String, dynamic> json) {
    final breakdown = json['feeBreakdown'] is Map<String, dynamic>
        ? json['feeBreakdown'] as Map<String, dynamic>
        : const <String, dynamic>{};
    return _FeeQuote(
      currency: (json['destinationAsset'] ?? breakdown['currency'] ?? 'KSH')
          .toString(),
      baseFee: _moneyValue(json['baseFee'] ?? breakdown['baseFee']),
      exciseDuty: _moneyValue(json['exciseDuty'] ?? breakdown['exciseDuty']),
      vat: _moneyValue(json['vat'] ?? breakdown['vat']),
      totalFee: _moneyValue(
        json['totalFee'] ?? json['nylePayFee'] ?? breakdown['customerFee'],
      ),
      totalDebit: _moneyValue(json['totalDebit'] ?? breakdown['totalDebit']),
      policy: (json['feePolicy'] ?? breakdown['policy'] ?? '').toString(),
    );
  }

  final String currency;
  final double baseFee;
  final double exciseDuty;
  final double vat;
  final double totalFee;
  final double totalDebit;
  final String policy;
}

class _TopUpForm extends StatelessWidget {
  const _TopUpForm({
    required this.rail,
    required this.busy,
    required this.profile,
    required this.phoneController,
    required this.bankSearchController,
    required this.bankAccountController,
    required this.amountController,
    required this.selectedBank,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.bankTopUpResult,
    required this.onRailChanged,
    required this.onBankSelected,
    required this.onSubmit,
  });

  final String rail;
  final bool busy;
  final UserProfile? profile;
  final TextEditingController phoneController;
  final TextEditingController bankSearchController;
  final TextEditingController bankAccountController;
  final TextEditingController amountController;
  final _BankOption? selectedBank;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final Map<String, dynamic>? bankTopUpResult;
  final ValueChanged<String> onRailChanged;
  final ValueChanged<_BankOption> onBankSelected;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    final isBank = rail == 'BANK';
    final query = bankSearchController.text.trim().toLowerCase();
    final matches = query.isEmpty
        ? const <_BankOption>[]
        : flutterwaveSupportedBanks
              .where(
                (bank) =>
                    bank.name.toLowerCase().startsWith(query) ||
                    bank.code.toLowerCase().startsWith(query),
              )
              .take(6)
              .toList();

    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const PaymentMethodHeader(
            title: 'Top Up NylePay',
            assets: [
              PaymentIcons.mpesa,
              PaymentIcons.airtel,
              PaymentIcons.bank,
            ],
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile, label: 'To NylePay account'),
          const SizedBox(height: 12),
          _NyleDropdownField(
            value: rail,
            label: 'Top up from',
            icon: Icons.add_card_outlined,
            items: const [
              DropdownMenuItem(
                value: 'MPESA',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.mpesa,
                  label: 'M-Pesa',
                ),
              ),
              DropdownMenuItem(
                value: 'AIRTEL',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.airtel,
                  label: 'Airtel Money',
                ),
              ),
              DropdownMenuItem(
                value: 'BANK',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.bank,
                  label: 'Bank',
                ),
              ),
            ],
            onChanged: onRailChanged,
          ),
          const SizedBox(height: 12),
          if (isBank) ...[
            const _BankTopUpNotice(),
            const SizedBox(height: 12),
            NyleTextField(
              controller: bankSearchController,
              label: 'Bank you will pay from',
              icon: Icons.account_balance_outlined,
            ),
            if (query.isNotEmpty) ...[
              const SizedBox(height: 8),
              _BankSuggestions(
                matches: matches,
                selectedBank: selectedBank,
                onSelected: onBankSelected,
              ),
            ],
            const SizedBox(height: 12),
            NyleTextField(
              controller: bankAccountController,
              label: 'Account you will pay from',
              icon: Icons.confirmation_number_outlined,
              keyboardType: TextInputType.number,
              maxLength: _bankAccountMaxLength,
              inputFormatters: _digitsOnly(_bankAccountMaxLength),
            ),
            if (bankTopUpResult != null) ...[
              const SizedBox(height: 12),
              _BankTopUpInstructions(result: bankTopUpResult!),
            ],
          ] else
            NyleTextField(
              controller: phoneController,
              label: rail == 'AIRTEL'
                  ? 'Airtel Money phone number'
                  : 'M-Pesa phone number',
              icon: Icons.phone_iphone,
              keyboardType: TextInputType.phone,
              maxLength: _phoneNumberLength,
              inputFormatters: _digitsOnly(_phoneNumberLength),
            ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
            inputFormatters: _digitsOnly(_amountMaxLength),
          ),
          const SizedBox(height: 12),
          _FeePreview(
            quote: feeQuote,
            loading: feeLoading,
            error: feeError,
            emptyText: 'NylePay top up fee will appear here.',
          ),
          const SizedBox(height: 16),
          SizedBox(
            width: double.infinity,
            child: FilledButton.icon(
              onPressed: busy ? null : () => onSubmit(),
              icon: busy
                  ? const SizedBox(
                      width: 16,
                      height: 16,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : const Icon(Icons.payments_outlined),
              label: Text(
                busy
                    ? 'Starting...'
                    : rail == 'BANK'
                    ? 'Generate bank transfer instructions'
                    : rail == 'MPESA'
                    ? 'Start M-Pesa top up'
                    : 'Start top up',
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _PayLocalForm extends StatelessWidget {
  const _PayLocalForm({
    required this.rail,
    required this.profile,
    required this.destinationController,
    required this.businessNumberController,
    required this.accountNumberController,
    required this.amountController,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.busy,
    required this.onRailChanged,
    required this.onSubmit,
  });

  final String rail;
  final UserProfile? profile;
  final TextEditingController destinationController;
  final TextEditingController businessNumberController;
  final TextEditingController accountNumberController;
  final TextEditingController amountController;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final bool busy;
  final ValueChanged<String> onRailChanged;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    final isPaybill = rail == 'PAYBILL';
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const PaymentMethodHeader(
            title: 'Pay Local',
            assets: [PaymentIcons.mpesa],
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          _NyleDropdownField(
            value: rail,
            label: 'Pay to',
            icon: Icons.local_atm_outlined,
            items: const [
              DropdownMenuItem(
                value: 'PAYBILL',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.mpesa,
                  label: 'M-Pesa Paybill',
                ),
              ),
              DropdownMenuItem(
                value: 'TILL',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.mpesa,
                  label: 'M-Pesa Till',
                ),
              ),
              DropdownMenuItem(
                value: 'POCHI',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.mpesa,
                  label: 'Pochi la Biashara',
                ),
              ),
              DropdownMenuItem(
                value: 'SEND_MONEY',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.mpesa,
                  label: 'Send to M-Pesa',
                ),
              ),
            ],
            onChanged: onRailChanged,
          ),
          const SizedBox(height: 12),
          if (isPaybill) ...[
            NyleTextField(
              controller: businessNumberController,
              label: 'Business number',
              icon: Icons.storefront_outlined,
              keyboardType: TextInputType.number,
              maxLength: _businessNumberMaxLength,
              inputFormatters: _digitsOnly(_businessNumberMaxLength),
            ),
            const SizedBox(height: 12),
            NyleTextField(
              controller: accountNumberController,
              label: 'Account number',
              icon: Icons.confirmation_number_outlined,
              keyboardType: TextInputType.number,
              maxLength: _paybillAccountMaxLength,
              inputFormatters: _digitsOnly(_paybillAccountMaxLength),
            ),
          ] else
            NyleTextField(
              controller: destinationController,
              label: _destinationHint(rail),
              icon: _destinationIcon(rail),
              keyboardType: TextInputType.phone,
              maxLength: _payLocalDestinationMaxLength(rail),
              inputFormatters: _digitsOnly(_payLocalDestinationMaxLength(rail)),
            ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
            inputFormatters: _digitsOnly(_amountMaxLength),
          ),
          const SizedBox(height: 12),
          _FeePreview(quote: feeQuote, loading: feeLoading, error: feeError),
          const SizedBox(height: 16),
          _SendButton(busy: busy, label: 'Send payment', onPressed: onSubmit),
        ],
      ),
    );
  }

  String _destinationHint(String rail) {
    return switch (rail) {
      'TILL' => 'Till number',
      'POCHI' => 'Pochi phone number',
      'SEND_MONEY' => 'Recipient phone number',
      _ => 'Destination',
    };
  }

  IconData _destinationIcon(String rail) {
    return switch (rail) {
      'TILL' => Icons.point_of_sale_outlined,
      'POCHI' => Icons.store_mall_directory_outlined,
      'SEND_MONEY' => Icons.person_outline,
      _ => Icons.outbox_outlined,
    };
  }
}

class _SendMobileMoneyForm extends StatelessWidget {
  const _SendMobileMoneyForm({
    required this.rail,
    required this.profile,
    required this.destinationController,
    required this.amountController,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.busy,
    required this.onRailChanged,
    required this.onSubmit,
  });

  final String rail;
  final UserProfile? profile;
  final TextEditingController destinationController;
  final TextEditingController amountController;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final bool busy;
  final ValueChanged<String> onRailChanged;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const PaymentMethodHeader(
            title: 'Send Mobile Money',
            assets: [PaymentIcons.mpesa, PaymentIcons.airtel],
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          _NyleDropdownField(
            value: rail,
            label: 'Send to',
            icon: Icons.phone_iphone,
            items: const [
              DropdownMenuItem(
                value: 'MPESA',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.mpesa,
                  label: 'M-Pesa',
                ),
              ),
              DropdownMenuItem(
                value: 'AIRTEL',
                child: PaymentMethodLabel(
                  asset: PaymentIcons.airtel,
                  label: 'Airtel Money',
                ),
              ),
            ],
            onChanged: onRailChanged,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: destinationController,
            label: _recipientLabel(rail),
            icon: Icons.person_outline,
            keyboardType: TextInputType.phone,
            maxLength: _phoneNumberLength,
            inputFormatters: _digitsOnly(_phoneNumberLength),
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
            inputFormatters: _digitsOnly(_amountMaxLength),
          ),
          const SizedBox(height: 12),
          _FeePreview(quote: feeQuote, loading: feeLoading, error: feeError),
          const SizedBox(height: 16),
          _SendButton(busy: busy, onPressed: onSubmit),
        ],
      ),
    );
  }

  String _recipientLabel(String rail) {
    return rail == 'AIRTEL'
        ? 'Airtel Money recipient number'
        : 'M-Pesa recipient number';
  }
}

class _MoveMoneyBankForm extends StatelessWidget {
  const _MoveMoneyBankForm({
    required this.profile,
    required this.bankSearchController,
    required this.bankAccountController,
    required this.amountController,
    required this.selectedBank,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.busy,
    required this.onBankSelected,
    required this.onSubmit,
  });

  final UserProfile? profile;
  final TextEditingController bankSearchController;
  final TextEditingController bankAccountController;
  final TextEditingController amountController;
  final _BankOption? selectedBank;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final bool busy;
  final ValueChanged<_BankOption> onBankSelected;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    final query = bankSearchController.text.trim().toLowerCase();
    final matches = query.isEmpty
        ? const <_BankOption>[]
        : flutterwaveSupportedBanks
              .where(
                (bank) =>
                    bank.name.toLowerCase().startsWith(query) ||
                    bank.code.toLowerCase().startsWith(query),
              )
              .take(6)
              .toList();

    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const PaymentMethodHeader(
            title: 'Move Money to Bank',
            assets: [PaymentIcons.bank],
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          NyleTextField(
            controller: bankSearchController,
            label: 'Search supported bank',
            icon: Icons.account_balance_outlined,
          ),
          if (query.isNotEmpty) ...[
            const SizedBox(height: 8),
            _BankSuggestions(
              matches: matches,
              selectedBank: selectedBank,
              onSelected: onBankSelected,
            ),
          ],
          const SizedBox(height: 12),
          NyleTextField(
            controller: bankAccountController,
            label: 'Bank account number',
            icon: Icons.confirmation_number_outlined,
            keyboardType: TextInputType.number,
            maxLength: _bankAccountMaxLength,
            inputFormatters: _digitsOnly(_bankAccountMaxLength),
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
            inputFormatters: _digitsOnly(_amountMaxLength),
          ),
          const SizedBox(height: 12),
          _FeePreview(quote: feeQuote, loading: feeLoading, error: feeError),
          const SizedBox(height: 16),
          _SendButton(busy: busy, label: 'Send to bank', onPressed: onSubmit),
        ],
      ),
    );
  }
}

class _BankSuggestions extends StatelessWidget {
  const _BankSuggestions({
    required this.matches,
    required this.selectedBank,
    required this.onSelected,
  });

  final List<_BankOption> matches;
  final _BankOption? selectedBank;
  final ValueChanged<_BankOption> onSelected;

  @override
  Widget build(BuildContext context) {
    if (matches.isEmpty) {
      return Container(
        width: double.infinity,
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: NyleColors.field,
          borderRadius: BorderRadius.circular(10),
          border: Border.all(color: NyleColors.border),
        ),
        child: const Text(
          'No supported NylePay bank found.',
          style: TextStyle(
            color: NyleColors.slate,
            fontWeight: FontWeight.w700,
          ),
        ),
      );
    }

    return Container(
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: NyleColors.border),
      ),
      child: Column(
        children: [
          for (var i = 0; i < matches.length; i++) ...[
            _BankSuggestionTile(
              bank: matches[i],
              selected: selectedBank?.code == matches[i].code,
              onTap: () => onSelected(matches[i]),
            ),
            if (i != matches.length - 1)
              const Divider(height: 1, color: NyleColors.border),
          ],
        ],
      ),
    );
  }
}

class _BankTopUpNotice extends StatelessWidget {
  const _BankTopUpNotice();

  @override
  Widget build(BuildContext context) {
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: NyleColors.blue.withValues(alpha: 0.08),
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: NyleColors.blue.withValues(alpha: 0.20)),
      ),
      child: const Text(
        'Bank top-up does not send a bank prompt. Generate instructions, then transfer from your bank app using the exact reference shown.',
        style: TextStyle(
          color: NyleColors.ink,
          fontWeight: FontWeight.w700,
          height: 1.35,
        ),
      ),
    );
  }
}

class _BankTopUpInstructions extends StatelessWidget {
  const _BankTopUpInstructions({required this.result});

  final Map<String, dynamic> result;

  @override
  Widget build(BuildContext context) {
    final rawDetails = result['bankDetails'];
    final details = rawDetails is Map
        ? rawDetails.cast<String, dynamic>()
        : <String, dynamic>{};
    final reference = _text(details['reference'] ?? result['reference']);
    final transactionCode = _text(result['transactionCode']);
    final rows = <({String label, String value})>[
      (label: 'Bank', value: _text(details['bankName'])),
      (label: 'Account name', value: _text(details['accountName'])),
      (label: 'Account number', value: _text(details['accountNumber'])),
      (label: 'Bank code', value: _text(details['bankCode'])),
      (label: 'SWIFT', value: _text(details['swiftCode'])),
      (label: 'Amount', value: _amount(details)),
      (label: 'Reference', value: reference),
      (label: 'Transaction code', value: transactionCode),
    ].where((row) => row.value.isNotEmpty).toList();

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: NyleColors.field,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: NyleColors.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'Bank transfer instructions',
            style: TextStyle(fontSize: 15, fontWeight: FontWeight.w900),
          ),
          const SizedBox(height: 6),
          const Text(
            'Open your bank app and send the exact amount to this NylePay account. Use the reference exactly so we can credit your wallet after the bank transfer clears.',
            style: TextStyle(
              color: NyleColors.slate,
              fontWeight: FontWeight.w600,
              height: 1.35,
            ),
          ),
          const SizedBox(height: 12),
          for (final row in rows) _BankInstructionRow(row: row),
        ],
      ),
    );
  }

  static String _text(Object? value) => (value ?? '').toString().trim();

  static String _amount(Map<String, dynamic> details) {
    final amount = _text(details['amount']);
    if (amount.isEmpty) return '';
    final currency = _text(details['currency']);
    return currency.isEmpty ? amount : '$currency $amount';
  }
}

class _BankInstructionRow extends StatelessWidget {
  const _BankInstructionRow({required this.row});

  final ({String label, String value}) row;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 112,
            child: Text(
              row.label,
              style: const TextStyle(
                color: NyleColors.slate,
                fontSize: 12,
                fontWeight: FontWeight.w800,
              ),
            ),
          ),
          Expanded(
            child: SelectableText(
              row.value,
              style: const TextStyle(fontWeight: FontWeight.w900),
            ),
          ),
          IconButton(
            tooltip: 'Copy',
            visualDensity: VisualDensity.compact,
            icon: const Icon(Icons.copy_outlined, size: 18),
            onPressed: () {
              Clipboard.setData(ClipboardData(text: row.value));
              ScaffoldMessenger.of(context).showSnackBar(
                SnackBar(
                  content: Text('${row.label} copied'),
                  behavior: SnackBarBehavior.floating,
                ),
              );
            },
          ),
        ],
      ),
    );
  }
}

class _BankSuggestionTile extends StatelessWidget {
  const _BankSuggestionTile({
    required this.bank,
    required this.selected,
    required this.onTap,
  });

  final _BankOption bank;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 11),
        child: Row(
          children: [
            Icon(
              selected ? Icons.check_circle : Icons.account_balance_outlined,
              color: selected ? NyleColors.teal : NyleColors.blue,
              size: 20,
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                bank.name,
                style: const TextStyle(fontWeight: FontWeight.w800),
              ),
            ),
            Text(
              bank.code,
              style: const TextStyle(
                color: NyleColors.slate,
                fontSize: 12,
                fontWeight: FontWeight.w800,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _VisaForm extends StatelessWidget {
  const _VisaForm({
    required this.profile,
    required this.recipientNameController,
    required this.cardNumberController,
    required this.cardCvvController,
    required this.countryController,
    required this.currencyController,
    required this.amountController,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.busy,
    required this.onSubmit,
  });

  final UserProfile? profile;
  final TextEditingController recipientNameController;
  final TextEditingController cardNumberController;
  final TextEditingController cardCvvController;
  final TextEditingController countryController;
  final TextEditingController currencyController;
  final TextEditingController amountController;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final bool busy;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const PaymentMethodHeader(
            title: 'Visa and Mastercard Transfers',
            assets: [PaymentIcons.visa, PaymentIcons.mastercard],
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          NyleTextField(
            controller: recipientNameController,
            label: 'Recipient name',
            icon: Icons.person_outline,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: cardNumberController,
            label: 'Visa card number',
            icon: Icons.credit_card,
            keyboardType: TextInputType.number,
            maxLength: _visaCardLength,
            inputFormatters: _digitsOnly(_visaCardLength),
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: cardCvvController,
            label: 'CVV',
            icon: Icons.lock_outline,
            keyboardType: TextInputType.number,
            maxLength: _cardCvvMaxLength,
            inputFormatters: _digitsOnly(_cardCvvMaxLength),
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: countryController,
            label: 'Recipient country',
            icon: Icons.public_outlined,
          ),
          const SizedBox(height: 12),
          Row(
            children: [
              Expanded(
                child: NyleTextField(
                  controller: currencyController,
                  label: 'Currency',
                  icon: Icons.attach_money,
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: NyleTextField(
                  controller: amountController,
                  label: 'Amount',
                  icon: Icons.payments_outlined,
                  keyboardType: TextInputType.number,
                  inputFormatters: _digitsOnly(_amountMaxLength),
                ),
              ),
            ],
          ),
          const SizedBox(height: 12),
          _FeePreview(quote: feeQuote, loading: feeLoading, error: feeError),
          const SizedBox(height: 16),
          _SendButton(busy: busy, label: 'Send transfer', onPressed: onSubmit),
        ],
      ),
    );
  }
}

class _NylePayPayForm extends StatelessWidget {
  const _NylePayPayForm({
    required this.profile,
    required this.merchantController,
    required this.referenceController,
    required this.currencyController,
    required this.amountController,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.busy,
    required this.onSubmit,
  });

  final UserProfile? profile;
  final TextEditingController merchantController;
  final TextEditingController referenceController;
  final TextEditingController currencyController;
  final TextEditingController amountController;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final bool busy;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'NylePay Pay',
            style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          NyleTextField(
            controller: merchantController,
            label: 'Merchant or subscription',
            icon: Icons.storefront_outlined,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: referenceController,
            label: 'Account, invoice, or subscription ID',
            icon: Icons.confirmation_number_outlined,
          ),
          const SizedBox(height: 12),
          Row(
            children: [
              Expanded(
                child: NyleTextField(
                  controller: currencyController,
                  label: 'Currency',
                  icon: Icons.attach_money,
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: NyleTextField(
                  controller: amountController,
                  label: 'Amount',
                  icon: Icons.payments_outlined,
                  keyboardType: TextInputType.number,
                  inputFormatters: _digitsOnly(_amountMaxLength),
                ),
              ),
            ],
          ),
          const SizedBox(height: 12),
          _FeePreview(
            quote: feeQuote,
            loading: feeLoading,
            error: feeError,
            emptyText: 'NylePay Pay transaction fee will appear here.',
          ),
          const SizedBox(height: 16),
          _SendButton(
            busy: busy,
            label: 'Pay with NylePay',
            onPressed: onSubmit,
          ),
        ],
      ),
    );
  }
}

class _PayPalForm extends StatelessWidget {
  const _PayPalForm({
    required this.profile,
    required this.emailController,
    required this.currencyController,
    required this.amountController,
    required this.feeQuote,
    required this.feeLoading,
    required this.feeError,
    required this.busy,
    required this.onSubmit,
  });

  final UserProfile? profile;
  final TextEditingController emailController;
  final TextEditingController currencyController;
  final TextEditingController amountController;
  final _FeeQuote? feeQuote;
  final bool feeLoading;
  final String? feeError;
  final bool busy;
  final Future<void> Function() onSubmit;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const PaymentMethodHeader(
            title: 'PayPal',
            assets: [PaymentIcons.paypal],
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          NyleTextField(
            controller: emailController,
            label: 'PayPal email',
            icon: Icons.alternate_email_outlined,
            keyboardType: TextInputType.emailAddress,
          ),
          const SizedBox(height: 12),
          Row(
            children: [
              Expanded(
                child: NyleTextField(
                  controller: currencyController,
                  label: 'Currency',
                  icon: Icons.attach_money,
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: NyleTextField(
                  controller: amountController,
                  label: 'Amount',
                  icon: Icons.payments_outlined,
                  keyboardType: TextInputType.number,
                  inputFormatters: _digitsOnly(_amountMaxLength),
                ),
              ),
            ],
          ),
          const SizedBox(height: 12),
          _FeePreview(
            quote: feeQuote,
            loading: feeLoading,
            error: feeError,
            emptyText: 'PayPal transaction fee will appear here.',
          ),
          const SizedBox(height: 16),
          _SendButton(busy: busy, label: 'Send to PayPal', onPressed: onSubmit),
        ],
      ),
    );
  }
}

class _FeePreview extends StatelessWidget {
  const _FeePreview({
    required this.quote,
    required this.loading,
    required this.error,
    this.emptyText = 'Transaction fee will appear here.',
  });

  final _FeeQuote? quote;
  final bool loading;
  final String? error;
  final String emptyText;

  @override
  Widget build(BuildContext context) {
    final quote = this.quote;
    final hasQuote = quote != null;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: NyleColors.field,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: NyleColors.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                loading
                    ? Icons.hourglass_empty_outlined
                    : Icons.receipt_long_outlined,
                size: 18,
                color: loading ? NyleColors.slate : NyleColors.blue,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  loading ? 'Checking fees...' : 'Transaction cost',
                  style: const TextStyle(
                    color: NyleColors.ink,
                    fontWeight: FontWeight.w900,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 9),
          if (error != null)
            Text(
              error!,
              style: const TextStyle(
                color: NyleColors.slate,
                fontWeight: FontWeight.w700,
              ),
            )
          else if (!hasQuote)
            Text(
              emptyText,
              style: const TextStyle(
                color: NyleColors.slate,
                fontWeight: FontWeight.w700,
              ),
            )
          else ...[
            _FeeLine(
              label: 'NylePay fee',
              value: _formatMoney(quote.currency, quote.baseFee),
            ),
            _FeeLine(
              label: 'KRA excise',
              value: _formatMoney(quote.currency, quote.exciseDuty),
            ),
            if (quote.vat > 0)
              _FeeLine(
                label: 'VAT',
                value: _formatMoney(quote.currency, quote.vat),
              ),
            const Divider(height: 16, color: NyleColors.border),
            _FeeLine(
              label: 'Total fee',
              value: _formatMoney(quote.currency, quote.totalFee),
              strong: true,
            ),
            _FeeLine(
              label: 'You pay',
              value: _formatMoney(quote.currency, quote.totalDebit),
              strong: true,
            ),
          ],
        ],
      ),
    );
  }
}

class _FeeLine extends StatelessWidget {
  const _FeeLine({
    required this.label,
    required this.value,
    this.strong = false,
  });

  final String label;
  final String value;
  final bool strong;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 3),
      child: Row(
        children: [
          Expanded(
            child: Text(
              label,
              style: TextStyle(
                color: strong ? NyleColors.ink : NyleColors.slate,
                fontWeight: strong ? FontWeight.w900 : FontWeight.w700,
              ),
            ),
          ),
          const SizedBox(width: 10),
          Text(
            value,
            style: TextStyle(
              color: strong ? NyleColors.ink : NyleColors.slate,
              fontWeight: strong ? FontWeight.w900 : FontWeight.w800,
            ),
          ),
        ],
      ),
    );
  }
}

class _TransactionAuthSheet extends StatefulWidget {
  const _TransactionAuthSheet({
    required this.pinVerifier,
    required this.biometricsEnabled,
  });

  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;

  @override
  State<_TransactionAuthSheet> createState() => _TransactionAuthSheetState();
}

class _TransactionAuthSheetState extends State<_TransactionAuthSheet> {
  String _input = '';

  void _tap(String value) {
    if (_input.length == 4) return;
    setState(() => _input += value);
    if (_input.length == 4) {
      Future<void>.delayed(const Duration(milliseconds: 120), () {
        if (!mounted) return;
        if (widget.pinVerifier.matches(_input)) {
          Navigator.of(context).pop(true);
          return;
        }
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Wrong PIN. Try again.'),
            behavior: SnackBarBehavior.floating,
          ),
        );
        setState(() => _input = '');
      });
    }
  }

  void _confirmWithBiometric() {
    Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: EdgeInsets.fromLTRB(
        24,
        18,
        24,
        24 + MediaQuery.viewInsetsOf(context).bottom,
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 44,
            height: 4,
            decoration: BoxDecoration(
              color: NyleColors.border,
              borderRadius: BorderRadius.circular(999),
            ),
          ),
          const SizedBox(height: 22),
          const Icon(Icons.lock_outline, color: NyleColors.blue, size: 34),
          const SizedBox(height: 10),
          const Text(
            'Authenticate to send',
            style: TextStyle(fontSize: 22, fontWeight: FontWeight.w900),
          ),
          const SizedBox(height: 7),
          const Text(
            'Enter your 4 digit PIN or use fingerprint.',
            textAlign: TextAlign.center,
            style: TextStyle(color: NyleColors.slate),
          ),
          const SizedBox(height: 22),
          PinDots(length: _input.length),
          const SizedBox(height: 18),
          NumberPad(
            onTap: _tap,
            onDelete: () {
              if (_input.isNotEmpty) {
                setState(() {
                  _input = _input.substring(0, _input.length - 1);
                });
              }
            },
            onBiometric: widget.biometricsEnabled
                ? _confirmWithBiometric
                : null,
          ),
        ],
      ),
    );
  }
}

class _NyleAccountSource extends StatelessWidget {
  const _NyleAccountSource({
    required this.profile,
    this.label = 'From NylePay account',
  });

  final UserProfile? profile;
  final String label;

  @override
  Widget build(BuildContext context) {
    final accountNumber = profile?.accountNumber.trim() ?? '';
    final displayValue = accountNumber.isEmpty
        ? 'Official account pending KYC'
        : profile?.maskedAccountNumber ?? '';

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: NyleColors.field,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: NyleColors.border),
      ),
      child: Row(
        children: [
          const Icon(
            Icons.account_balance_wallet_outlined,
            color: NyleColors.blue,
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  label,
                  style: TextStyle(
                    color: NyleColors.slate,
                    fontSize: 12,
                    fontWeight: FontWeight.w700,
                  ),
                ),
                const SizedBox(height: 3),
                Text(
                  displayValue,
                  style: const TextStyle(
                    color: NyleColors.ink,
                    fontSize: 15,
                    fontWeight: FontWeight.w900,
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _NyleDropdownField extends StatelessWidget {
  const _NyleDropdownField({
    required this.value,
    required this.label,
    required this.icon,
    required this.items,
    required this.onChanged,
  });

  final String value;
  final String label;
  final IconData icon;
  final List<DropdownMenuItem<String>> items;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) {
    return DropdownButtonFormField<String>(
      initialValue: value,
      items: items,
      onChanged: (value) {
        if (value != null) onChanged(value);
      },
      decoration: InputDecoration(
        hintText: label,
        prefixIcon: Icon(icon),
        filled: true,
        fillColor: NyleColors.field,
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.blue, width: 1.5),
        ),
      ),
    );
  }
}

class _SendButton extends StatelessWidget {
  const _SendButton({
    required this.busy,
    required this.onPressed,
    this.label = 'Send',
  });

  final bool busy;
  final Future<void> Function() onPressed;
  final String label;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: double.infinity,
      child: FilledButton.icon(
        onPressed: busy ? null : () => onPressed(),
        icon: busy
            ? const SizedBox(
                width: 16,
                height: 16,
                child: CircularProgressIndicator(strokeWidth: 2),
              )
            : const Icon(Icons.near_me_outlined),
        label: Text(busy ? 'Sending...' : label),
      ),
    );
  }
}

const _phoneNumberLength = 10;
const _visaCardLength = 16;
const _cardCvvMinLength = 3;
const _cardCvvMaxLength = 4;
const _bankAccountMinLength = 6;
const _bankAccountMaxLength = 16;
const _businessNumberMaxLength = 8;
const _paybillAccountMaxLength = 20;
const _amountMaxLength = 9;

List<TextInputFormatter> _digitsOnly(int maxLength) {
  return [
    FilteringTextInputFormatter.digitsOnly,
    LengthLimitingTextInputFormatter(maxLength),
  ];
}

bool _isExactDigits(String value, int length) {
  final trimmed = value.trim();
  return trimmed.length == length && RegExp(r'^\d+$').hasMatch(trimmed);
}

bool _isDigitsInRange(String value, int minLength, int maxLength) {
  final trimmed = value.trim();
  return trimmed.length >= minLength &&
      trimmed.length <= maxLength &&
      RegExp(r'^\d+$').hasMatch(trimmed);
}

bool _isValidEmail(String value) {
  return RegExp(r'^[^@\s]+@[^@\s]+\.[^@\s]+$').hasMatch(value.trim());
}

double _moneyValue(Object? value) {
  if (value is num) return value.toDouble();
  if (value == null) return 0;
  return double.tryParse(value.toString()) ?? 0;
}

String _formatMoney(String currency, double amount) {
  final normalized = currency.trim().isEmpty ? 'KSH' : currency.trim();
  return '$normalized ${amount.toStringAsFixed(2)}';
}

bool _isAmountAtLeast(String value, int minimum) {
  final amount = int.tryParse(value.trim());
  return amount != null && amount >= minimum;
}

bool _isPhoneRail(String rail) {
  return rail == 'POCHI' || rail == 'SEND_MONEY';
}

int _payLocalDestinationMaxLength(String rail) {
  return _isPhoneRail(rail) ? _phoneNumberLength : 7;
}

String _railLabel(String rail) {
  return switch (rail) {
    'PAYBILL' => 'Paybill',
    'TILL' => 'Till',
    'POCHI' => 'Pochi',
    'SEND_MONEY' => 'M-Pesa',
    _ => 'Payment',
  };
}

class _BankOption {
  const _BankOption({required this.name, required this.code});

  final String name;
  final String code;
}

const flutterwaveSupportedBanks = [
  _BankOption(name: 'Absa Bank Kenya', code: 'ABS'),
  _BankOption(name: 'Bank of Africa', code: 'BOA'),
  _BankOption(name: 'Co-operative Bank', code: 'COO'),
  _BankOption(name: 'Consolidated Bank', code: 'CNS'),
  _BankOption(name: 'Diamond Trust Bank', code: 'DTB'),
  _BankOption(name: 'Equity Bank', code: 'EQB'),
  _BankOption(name: 'Family Bank', code: 'FAM'),
  _BankOption(name: 'First Community Bank', code: 'FCB'),
  _BankOption(name: 'Gulf African Bank', code: 'GAB'),
  _BankOption(name: 'I&M Bank', code: 'IMB'),
  _BankOption(name: 'KCB Bank Kenya', code: 'KCB'),
  _BankOption(name: 'NCBA Bank', code: 'NCBA'),
  _BankOption(name: 'NIC Bank', code: 'NIC'),
  _BankOption(name: 'Stanbic Bank', code: 'STB'),
  _BankOption(name: 'Standard Chartered', code: 'SCB'),
];

class BehaviorLine extends StatelessWidget {
  const BehaviorLine({super.key, required this.title, required this.body});

  final String title;
  final String body;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Icon(Icons.check_circle, color: NyleColors.teal, size: 20),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: const TextStyle(fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 3),
                Text(body, style: const TextStyle(color: NyleColors.slate)),
              ],
            ),
          ),
        ],
      ),
    );
  }
}
